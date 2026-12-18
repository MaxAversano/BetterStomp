package main

// Le tue morti nelle ultime partite sulla Landa: quando, dove e contro chi.
// Timeline delle partite dal client di League (/lol-match-history/v1/game-timelines), salvate su disco.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type DeathStats struct {
	Games     int            `json:"games"`
	Deaths    int            `json:"deaths"`
	PerGame   float64        `json:"perGame"`
	Early     int            `json:"early"`     // prima del 14°
	Mid       int            `json:"mid"`       // 14-25
	Late      int            `json:"late"`      // dopo il 25°
	Zones     map[string]int `json:"zones"`     // corsia, giungla, fiume
	EnemyHalf int            `json:"enemyHalf"` // nella metà mappa nemica
	Solo      int            `json:"solo"`      // uccisioni senza aiuti (1 contro 1)
	Killers   []DeathKiller  `json:"killers"`
	Tips      []string       `json:"tips"`
	Points    [][3]float64   `json:"points"` // x, y (0..1), minuto
}

type DeathKiller struct {
	Champion int `json:"champion"`
	N        int `json:"n"`
}

type tlDeath struct {
	Min    float64 `json:"m"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Killer int     `json:"k"` // campione
	Assist int     `json:"a"`
	Blue   bool    `json:"b"`
}

var (
	deathMu    sync.Mutex
	deathCache *DeathStats
	deathAt    time.Time
)

func deathDir() string {
	d := filepath.Join(dataDir, "timeline")
	os.MkdirAll(d, 0o755)
	return d
}

// morti del giocatore in una partita (dal disco se già lette)
func gameDeaths(gameID int64, puuid string) ([]tlDeath, bool) {
	path := filepath.Join(deathDir(), fmt.Sprintf("%d.json", gameID))
	var cached []tlDeath
	if readJSON(path, &cached) == nil && cached != nil {
		return cached, true
	}
	var g lcuGame
	if lcu.getJSON(fmt.Sprintf("/lol-match-history/v1/games/%d", gameID), &g) != nil {
		return nil, false
	}
	me, myTeam := 0, 0
	champOf := map[int]int{}
	for _, p := range g.Participants {
		champOf[p.ParticipantID] = p.ChampionID
	}
	for _, id := range g.Identities {
		if id.Player.Puuid == puuid {
			me = id.ParticipantID
		}
	}
	for _, p := range g.Participants {
		if p.ParticipantID == me {
			myTeam = p.TeamID
		}
	}
	if me == 0 {
		return nil, false
	}
	var tl struct {
		Frames []struct {
			Events []struct {
				Type      string `json:"type"`
				Timestamp int64  `json:"timestamp"`
				Killer    int    `json:"killerId"`
				Victim    int    `json:"victimId"`
				Assists   []int  `json:"assistingParticipantIds"`
				Position  struct {
					X float64 `json:"x"`
					Y float64 `json:"y"`
				} `json:"position"`
			} `json:"events"`
		} `json:"frames"`
	}
	if lcu.getJSON(fmt.Sprintf("/lol-match-history/v1/game-timelines/%d", gameID), &tl) != nil || len(tl.Frames) == 0 {
		return nil, false
	}
	out := []tlDeath{}
	for _, f := range tl.Frames {
		for _, e := range f.Events {
			if e.Type != "CHAMPION_KILL" || e.Victim != me {
				continue
			}
			out = append(out, tlDeath{Min: float64(e.Timestamp) / 60000, X: e.Position.X, Y: e.Position.Y,
				Killer: champOf[e.Killer], Assist: len(e.Assists), Blue: myTeam == 100})
		}
	}
	writeJSON(path, out)
	return out, true
}

func zoneOf(x, y float64) string {
	const S = 14870.0
	switch {
	case x < 3200 && y < 3200 || x > 11700 && y > 11700:
		return "base"
	case x < 2500 && y > 4000 || y > 12300 && x < 11000:
		return "corsia top"
	case y < 2500 && x > 4000 || x > 12300 && y < 11000:
		return "corsia bot"
	case math.Abs(x-y) < 1500:
		return "corsia mid"
	case math.Abs(x+y-S) < 1500:
		return "fiume"
	}
	return "giungla"
}

func deathAnalysis() *DeathStats {
	deathMu.Lock()
	if deathCache != nil && time.Since(deathAt) < 5*time.Minute {
		d := deathCache
		deathMu.Unlock()
		return d
	}
	deathMu.Unlock()
	cs := getClientState()
	p := ownProfile(false)
	if p == nil || cs.Summoner == nil || cs.Summoner.Puuid == "" {
		return &DeathStats{}
	}
	puuid := cs.Summoner.Puuid // puuid del client (quello del server può essere diverso)
	st := &DeathStats{Zones: map[string]int{}}
	killers := map[int]int{}
	n := 0
	for _, m := range p.Matches {
		if n >= 20 {
			break
		}
		if m.Remake || (m.Queue != 420 && m.Queue != 440 && m.Queue != 400 && m.Queue != 430 && m.Queue != 490) {
			continue
		}
		var id int64
		fmt.Sscan(strings.TrimLeft(gameNum(m.ID), "_"), &id)
		if id == 0 {
			continue
		}
		ds, ok := gameDeaths(id, puuid)
		if !ok {
			continue
		}
		n++
		for _, d := range ds {
			st.Deaths++
			switch {
			case d.Min < 14:
				st.Early++
			case d.Min < 25:
				st.Mid++
			default:
				st.Late++
			}
			st.Zones[zoneOf(d.X, d.Y)]++
			mine := d.X+d.Y < 14870
			if !d.Blue {
				mine = !mine
			}
			if !mine {
				st.EnemyHalf++
			}
			if d.Assist == 0 && d.Killer > 0 {
				st.Solo++
			}
			if d.Killer > 0 {
				killers[d.Killer]++
			}
			x, y := d.X/14870, d.Y/14870
			if !d.Blue { // tutto visto dal lato blu
				x, y = 1-x, 1-y
			}
			st.Points = append(st.Points, [3]float64{x, y, d.Min})
		}
	}
	st.Games = n
	if n > 0 {
		st.PerGame = float64(st.Deaths) / float64(n)
	}
	for c, k := range killers {
		st.Killers = append(st.Killers, DeathKiller{c, k})
	}
	sort.Slice(st.Killers, func(i, j int) bool { return st.Killers[i].N > st.Killers[j].N })
	if len(st.Killers) > 5 {
		st.Killers = st.Killers[:5]
	}
	// consigli concreti, solo se il dato è netto
	if st.Deaths >= 10 {
		f := func(a int) float64 { return float64(a) / float64(st.Deaths) }
		if f(st.Early) >= 0.45 {
			st.Tips = append(st.Tips, fmt.Sprintf("%.0f%% delle morti prima del 14° minuto: in corsia gioca più sul sicuro finché non hai il primo oggetto.", f(st.Early)*100))
		}
		if f(st.EnemyHalf) >= 0.55 {
			st.Tips = append(st.Tips, fmt.Sprintf("%.0f%% delle morti nella metà mappa nemica: quando spingi senza visione, fermati prima.", f(st.EnemyHalf)*100))
		}
		if f(st.Solo) >= 0.35 {
			st.Tips = append(st.Tips, fmt.Sprintf("%.0f%% delle morti in 1 contro 1: scegli meglio gli scontri (livello, oggetti, ricariche).", f(st.Solo)*100))
		}
		if z := st.Zones["fiume"] + st.Zones["giungla"]; f(z) >= 0.5 {
			st.Tips = append(st.Tips, fmt.Sprintf("%.0f%% delle morti tra giungla e fiume: muoviti con i compagni o dopo aver piazzato un ward.", f(z)*100))
		}
		if st.PerGame >= 7 {
			st.Tips = append(st.Tips, fmt.Sprintf("%.1f morti a partita: anche una in meno a partita si sente sul win rate.", st.PerGame))
		}
	}
	deathMu.Lock()
	deathCache, deathAt = st, time.Now()
	deathMu.Unlock()
	return st
}
