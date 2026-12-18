package main

// Partita in corso: i dieci giocatori con rango, forma, campione, maestria, rune, incantesimi
// ed etichette (OTP, serie, smurf), più il matchup di corsia. Dati dal client di League
// (gioco e launcher), senza chiave Riot.

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type LiveRosterPlayer struct {
	Puuid     string     `json:"puuid"`
	Name      string     `json:"name"`
	Tag       string     `json:"tag"`
	Champion  int        `json:"champion"`
	Team      int        `json:"team"` // 1 alleati, 2 nemici
	Pos       string     `json:"pos"`
	Me        bool       `json:"me"`
	Spells    []int      `json:"spells"`
	Keystone  int        `json:"keystone"`
	SecTree   int        `json:"secTree"`
	Tier      string     `json:"tier"`
	Division  string     `json:"division"`
	LP        int        `json:"lp"`
	Wins      int        `json:"wins"`
	Losses    int        `json:"losses"`
	Level     int        `json:"level"`
	Recent    []bool     `json:"recent"`
	ChampG    int        `json:"champGames"`
	ChampW    int        `json:"champWins"`
	MainChamp int        `json:"mainChamp"`
	Mastery   *CSMastery `json:"mastery,omitempty"`
	Tags      []string   `json:"tags"`
	Threat    int        `json:"threat"` // 0 nessuno, 1 attenzione, 2 pericoloso
	Loading   bool       `json:"loading"`
}

type LiveRoster struct {
	Active   bool               `json:"active"`
	Mode     string             `json:"mode"`
	Queue    int                `json:"queue"`
	MyPos    string             `json:"myPos"`
	MyChamp  int                `json:"myChamp"`
	Opponent int                `json:"opponent"`
	Allies   []LiveRosterPlayer `json:"allies"`
	Enemies  []LiveRosterPlayer `json:"enemies"`
	AvgAlly  string             `json:"avgAlly"`
	AvgEnemy string             `json:"avgEnemy"`
	Matchup  *MatchupInfo       `json:"matchup,omitempty"`
}

var spellIDs = map[string]int{"SummonerBoost": 1, "SummonerExhaust": 3, "SummonerFlash": 4, "SummonerHaste": 6, "SummonerHeal": 7,
	"SummonerSmite": 11, "SummonerTeleport": 12, "SummonerMana": 13, "SummonerDot": 14, "SummonerBarrier": 21, "SummonerSnowball": 32,
	"S12_SummonerTeleportUpgrade": 12, "SummonerSmiteAvatarOffensive": 11, "SummonerSmiteAvatarUtility": 11, "SummonerSmiteAvatarDefensive": 11}

var reSpell = regexp.MustCompile(`SummonerSpell_([A-Za-z0-9_]+?)_DisplayName`)

func spellFromRaw(raw string) int {
	if m := reSpell.FindStringSubmatch(raw); m != nil {
		if id, ok := spellIDs[m[1]]; ok {
			return id
		}
		for k, id := range spellIDs {
			if strings.HasPrefix(m[1], k) {
				return id
			}
		}
	}
	return 0
}

var posOrder = map[string]int{"TOP": 0, "JUNGLE": 1, "MIDDLE": 2, "BOTTOM": 3, "UTILITY": 4}

var (
	aliasMu    sync.Mutex
	aliasCache = map[string]string{}
	rosterMu   sync.Mutex
	rosterLast *LiveRoster
	rosterAt   time.Time
	rosterKey  string
)

func puuidByRiotID(name, tag string) string {
	if name == "" || tag == "" {
		return ""
	}
	k := strings.ToLower(name + "#" + tag)
	aliasMu.Lock()
	if v, ok := aliasCache[k]; ok {
		aliasMu.Unlock()
		return v
	}
	aliasMu.Unlock()
	var a struct {
		Puuid string `json:"puuid"`
	}
	lcu.getJSON("/lol-summoner/v1/alias/lookup?"+url.Values{"gameName": {name}, "tagLine": {tag}}.Encode(), &a)
	if a.Puuid != "" {
		aliasMu.Lock()
		aliasCache[k] = a.Puuid
		aliasMu.Unlock()
	}
	return a.Puuid
}

func avgRank(list []LiveRosterPlayer) string {
	sum, n := 0, 0
	for _, p := range list {
		if v := lpValue(p.Tier, p.Division, p.LP); v >= 0 {
			sum += v
			n++
		}
	}
	if n == 0 {
		return ""
	}
	v := sum / n
	if v >= 7*400 {
		return tierIT["MASTER"] + "+"
	}
	ti := v / 400
	div := []string{"IV", "III", "II", "I"}[(v%400)/100]
	return rankShort(Tiers[ti], div)
}

// giocatori della partita: dal gioco (nomi, ruoli, rune, incantesimi) e dal client (puuid, rango)
func liveRoster() *LiveRoster {
	d, _ := live.snapshot()
	cs := getClientState()
	lobby := cs.Lobby
	if d == nil && len(lobby) == 0 {
		return &LiveRoster{}
	}
	key := ""
	if d != nil {
		for _, p := range d.AllPlayers {
			key += p.RiotID + p.ChampionName
		}
	} else {
		for _, p := range lobby {
			key += p.Puuid
		}
	}
	rosterMu.Lock()
	if rosterLast != nil && rosterKey == key && time.Since(rosterAt) < 20*time.Second {
		r := rosterLast
		rosterMu.Unlock()
		return r
	}
	rosterMu.Unlock()

	r := &LiveRoster{Active: true, Queue: cs.QueueID}
	r.Mode = map[int]string{420: "ranked", 440: "flex", 450: "aram", 400: "normal", 430: "normal", 490: "normal"}[cs.QueueID]
	mePuuid := ""
	if cs.Summoner != nil {
		mePuuid = cs.Summoner.Puuid
	}
	var all []LiveRosterPlayer
	if d != nil {
		myTeam := ""
		for _, p := range d.AllPlayers {
			if samePlayer(p, d.ActivePlayer.RiotID, d.ActivePlayer.RiotName) || samePlayer(p, d.ActivePlayer.SummonerName, "") {
				myTeam = p.Team
			}
		}
		for _, p := range d.AllPlayers {
			name, tag := p.RiotName, ""
			if i := strings.LastIndex(p.RiotID, "#"); i > 0 {
				name, tag = p.RiotID[:i], p.RiotID[i+1:]
			}
			if name == "" {
				name = p.SummonerName
			}
			lp := LiveRosterPlayer{Name: name, Tag: tag, Champion: champByName(champDDID(p.ChampionName)), Team: 2,
				Pos: strings.ToUpper(p.Position), Keystone: p.Runes.Keystone.ID, SecTree: p.Runes.Secondary.ID}
			if p.Team == myTeam {
				lp.Team = 1
			}
			if lp.Pos == "NONE" || lp.Pos == "" {
				lp.Pos = ""
			}
			for _, raw := range []string{p.Spells.One.Raw, p.Spells.Two.Raw} {
				lp.Spells = append(lp.Spells, spellFromRaw(raw))
			}
			lp.Me = samePlayer(p, d.ActivePlayer.RiotID, d.ActivePlayer.RiotName)
			// puuid dal client se la partita è nella lobby, altrimenti dal Riot ID
			for _, l := range lobby {
				if l.Champion == lp.Champion && l.Puuid != "" {
					lp.Puuid = l.Puuid
				}
			}
			all = append(all, lp)
		}
	} else {
		for _, l := range lobby {
			all = append(all, LiveRosterPlayer{Puuid: l.Puuid, Name: l.Name, Champion: l.Champion, Team: l.Team, Me: l.Puuid != "" && l.Puuid == mePuuid})
		}
	}
	var wg sync.WaitGroup
	for i := range all {
		wg.Add(1)
		go func(p *LiveRosterPlayer) {
			defer wg.Done()
			if p.Puuid == "" {
				p.Puuid = puuidByRiotID(p.Name, p.Tag)
			}
			if p.Me && mePuuid != "" {
				p.Puuid = mePuuid
			}
			if p.Pos == "" && p.Champion > 0 && !getSettings().OpggOff && r.Mode != "aram" {
				p.Pos = opgg.mainPos(p.Champion)
			}
			if p.Puuid == "" {
				return
			}
			enrichLivePlayer(p)
		}(&all[i])
	}
	wg.Wait()
	// ruoli doppi (stima dal campione): il secondo resta senza ruolo
	for t := 1; t <= 2; t++ {
		seen := map[string]bool{}
		for i := range all {
			if all[i].Team == t && all[i].Pos != "" {
				if seen[all[i].Pos] {
					all[i].Pos = ""
				}
				seen[all[i].Pos] = true
			}
		}
	}
	for _, p := range all {
		if p.Team == 1 {
			r.Allies = append(r.Allies, p)
		} else {
			r.Enemies = append(r.Enemies, p)
		}
		if p.Me {
			r.MyPos, r.MyChamp = p.Pos, p.Champion
		}
	}
	byPos := func(l []LiveRosterPlayer) {
		sort.SliceStable(l, func(i, j int) bool {
			a, okA := posOrder[l[i].Pos]
			b, okB := posOrder[l[j].Pos]
			if !okA {
				a = 9
			}
			if !okB {
				b = 9
			}
			return a < b
		})
	}
	byPos(r.Allies)
	byPos(r.Enemies)
	r.AvgAlly, r.AvgEnemy = avgRank(r.Allies), avgRank(r.Enemies)
	for _, e := range r.Enemies {
		if r.MyPos != "" && e.Pos == r.MyPos {
			r.Opponent = e.Champion
		}
	}
	if r.Opponent > 0 && r.MyChamp > 0 && !getSettings().OpggOff && (r.Mode == "ranked" || r.Mode == "flex" || r.Mode == "normal") {
		if g, err := opggMatchupGuide(r.MyChamp, r.Opponent, r.MyPos); err == nil {
			mi := &MatchupInfo{Opponent: r.Opponent, Tip: strings.TrimSpace(g.Tip), Advantage: g.Adv}
			for _, s := range g.Spells {
				mi.Games += s.Play
				mi.WinRate += float64(s.Win)
			}
			if mi.Games > 0 {
				mi.WinRate /= float64(mi.Games)
				r.Matchup = mi
			}
		}
	}
	rosterMu.Lock()
	rosterLast, rosterAt, rosterKey = r, time.Now(), key
	rosterMu.Unlock()
	return r
}

func enrichLivePlayer(p *LiveRosterPlayer) {
	c := csPlayerData(p.Puuid)
	p.Tier, p.Division, p.LP, p.Wins, p.Losses, p.Level = c.rank.Tier, c.rank.Division, c.rank.LeaguePoints, c.rank.Wins, c.rank.Losses, c.level
	if p.Tag == "" && c.tag != "" {
		p.Name, p.Tag = c.name, c.tag
	}
	if len(c.wins) > 10 {
		p.Recent = c.wins[:10]
	} else {
		p.Recent = c.wins
	}
	count := map[int]int{}
	for j, ch := range c.champs {
		count[ch]++
		if ch == p.Champion {
			p.ChampG++
			if c.wins[j] {
				p.ChampW++
			}
		}
	}
	for ch, n := range count {
		if n > count[p.MainChamp] {
			p.MainChamp = ch
		}
	}
	for _, m := range fetchMastery(p.Puuid, c.sumID) {
		if m.Champ == p.Champion {
			mm := m
			p.Mastery = &mm
		}
	}
	// etichette e pericolosità
	share := 0.0
	if len(c.champs) > 0 {
		share = float64(count[p.MainChamp]) / float64(len(c.champs))
	}
	if len(c.champs) >= 8 && share >= 0.6 && p.MainChamp == p.Champion {
		p.Tags = append(p.Tags, "OTP")
		p.Threat += 2
	} else if p.Mastery != nil && p.Mastery.Points >= 300000 {
		p.Tags = append(p.Tags, "Main "+fmtK(p.Mastery.Points))
		p.Threat++
	}
	streak := 0
	for j, w := range c.wins {
		if j == 0 || w == c.wins[0] {
			streak++
		} else {
			break
		}
	}
	if streak >= 3 && len(c.wins) > 0 {
		if c.wins[0] {
			p.Tags = append(p.Tags, fmt.Sprintf("🔥 %d vinte di fila", streak))
			p.Threat++
		} else {
			p.Tags = append(p.Tags, fmt.Sprintf("%d perse di fila", streak))
		}
	}
	if p.Champion > 0 && p.ChampG == 0 && len(c.champs) >= 10 && (p.Mastery == nil || p.Mastery.Points < 20000) {
		p.Tags = append(p.Tags, "Primo game col campione")
	}
	if g := p.Wins + p.Losses; p.Losses > 0 && g >= 20 && p.Level > 0 && p.Level < 80 && float64(p.Wins)/float64(g) >= 0.62 {
		p.Tags = append(p.Tags, "Possibile smurf")
		p.Threat += 2
	}
	if p.ChampG >= 5 && float64(p.ChampW)/float64(p.ChampG) >= 0.65 {
		p.Threat++
	}
	if p.Threat > 2 {
		p.Threat = 2
	}
}

var rosterBusy sync.Mutex

// ultima squadra calcolata, senza attese (per l'overlay); se è vecchia si aggiorna in sottofondo
func rosterCached() *LiveRoster {
	rosterMu.Lock()
	r, at := rosterLast, rosterAt
	rosterMu.Unlock()
	if (r == nil || time.Since(at) > 20*time.Second) && rosterBusy.TryLock() {
		go func() {
			defer rosterBusy.Unlock()
			liveRoster()
		}()
	}
	if r == nil || !r.Active || time.Since(at) > 10*time.Minute {
		return nil
	}
	return r
}

// Il tuo piano in partita: le rune che hai davvero (dal client), gli incantesimi e l'ordine
// degli oggetti e delle abilità della build adattata all'avversario. Solo da leggere, niente scelte.
type LivePlan struct {
	Champion  int    `json:"champion"`
	Opponent  int    `json:"opponent"`
	Primary   int    `json:"primary"`
	Secondary int    `json:"secondary"`
	Perks     []int  `json:"perks"`
	RuneName  string `json:"runeName"`
	Spells    []int  `json:"spells"`
	Starting  []int  `json:"starting"`
	Core      []int  `json:"core"`
	Boots     int    `json:"boots"`
	After     []int  `json:"after"`
	Skills    string `json:"skills"`   // priorità, es. Q>E>W
	SkillSeq  string `json:"skillSeq"` // primi livelli
	Source    string `json:"source"`
}

func livePlan() LivePlan {
	ro := liveRoster()
	var p LivePlan
	if ro == nil || !ro.Active || ro.MyChamp == 0 {
		return p
	}
	p.Champion, p.Opponent = ro.MyChamp, ro.Opponent
	for _, a := range ro.Allies {
		if a.Me {
			p.Spells = a.Spells
		}
	}
	var cur struct {
		Name      string `json:"name"`
		Primary   int    `json:"primaryStyleId"`
		Secondary int    `json:"subStyleId"`
		Perks     []int  `json:"selectedPerkIds"`
	}
	if lcu.getJSON("/lol-perks/v1/currentpage", &cur) == nil && len(cur.Perks) > 0 {
		p.Primary, p.Secondary, p.Perks, p.RuneName = cur.Primary, cur.Secondary, cur.Perks, cur.Name
	}
	mode := ro.Mode
	if mode == "" {
		mode = "ranked"
	}
	pos := ro.MyPos
	if mode == "aram" {
		pos = ""
	}
	b := resolveBuildVs(ro.MyChamp, pos, mode, "", true, 0, ro.Opponent)
	p.Starting, p.Core, p.Skills, p.SkillSeq, p.Source = b.Starting, b.Core, b.Skills, b.SkillSeq, b.Source
	if len(b.Variants) > 0 {
		v := b.Variants[0]
		p.Core, p.Boots, p.After = v.Core, v.Boots, v.Situational
	} else {
		p.After = b.Situational
	}
	if len(p.Perks) == 0 && b.Runes != nil { // se non riesco a leggere le tue rune, quelle della build
		p.Primary, p.Secondary, p.Perks = b.Runes.Primary, b.Runes.Secondary, b.Runes.Perks
	}
	if len(p.After) > 5 {
		p.After = p.After[:5]
	}
	return p
}
