package main

// Timer degli incantesimi nemici: tenendo Tab clicchi l'icona del Flash (o altro) di un nemico
// e BetterStomp calcola quando torna pronto (stivali di Ionia compresi).

import (
	"strconv"
	"strings"
)

var spellInfo = map[int]struct {
	Key, Name string
	CD        float64
}{
	1: {"SummonerBoost", "Purificazione", 240}, 3: {"SummonerExhaust", "Spossatezza", 240}, 4: {"SummonerFlash", "Flash", 300},
	6: {"SummonerHaste", "Spettro", 240}, 7: {"SummonerHeal", "Cura", 240}, 11: {"SummonerSmite", "Punizione", 90},
	12: {"SummonerTeleport", "Teletrasporto", 360}, 13: {"SummonerMana", "Chiarezza", 240}, 14: {"SummonerDot", "Incendio", 180},
	21: {"SummonerBarrier", "Barriera", 180}, 32: {"SummonerSnowball", "Segna", 80},
}

func playerKey(p LiveRosterPlayer) string { return strings.ToLower(p.Name + "#" + p.Tag) }

func spellSlots(p LiveRosterPlayer, gt float64) []OSpell {
	live.mu.RLock()
	defer live.mu.RUnlock()
	var out []OSpell
	for i, id := range p.Spells {
		si, ok := spellInfo[id]
		if !ok {
			continue
		}
		k := playerKey(p) + "|" + strconv.Itoa(i) + "|" + strconv.Itoa(id)
		sp := OSpell{Key: k, Icon: si.Key}
		if at, ok := live.spells[k]; ok {
			if at > gt {
				sp.Left = at - gt
			} else if gt-at < 6 {
				sp.Just = true
			}
		}
		out = append(out, sp)
	}
	return out
}

// tempo di ricarica con la velocità incantesimi dell'evocatore (stivali di Ionia +10)
func spellCooldown(name string, id int) float64 {
	cd := spellInfo[id].CD
	haste := 0.0
	if d, _ := live.snapshot(); d != nil {
		for _, p := range d.AllPlayers {
			n := p.RiotName
			if i := strings.LastIndex(p.RiotID, "#"); i > 0 {
				n = p.RiotID[:i] + "#" + p.RiotID[i+1:]
			}
			if strings.EqualFold(n, name) || strings.EqualFold(p.RiotID, name) {
				for _, it := range p.Items {
					if it.ItemID == 3158 { // Stivali dell'acume di Ionia
						haste += 10
					}
				}
			}
		}
	}
	return cd * 100 / (100 + haste)
}

func toggleSpellTimer(key string) {
	parts := strings.Split(key, "|")
	if len(parts) != 3 {
		return
	}
	id := atoi(parts[2])
	_, gt := live.snapshot()
	cd := spellCooldown(parts[0], id)
	live.mu.Lock()
	defer live.mu.Unlock()
	if at, ok := live.spells[key]; ok && at > gt {
		delete(live.spells, key) // secondo clic: annullato
		return
	}
	live.spells[key] = gt + cd
}

// riquadro sempre visibile con i timer in corso
func spellWidget(o OverlaySettings, gt float64) *OWidget {
	ro := rosterCached()
	if ro == nil {
		return nil
	}
	var lines []OLine
	for _, p := range ro.Enemies {
		for _, sp := range spellSlots(p, gt) {
			if sp.Left <= 0 && !sp.Just {
				continue
			}
			id := atoi(strings.Split(sp.Key, "|")[2])
			l := OLine{Text: spellInfo[id].Name + "  ·  " + champName(p.Champion), Color: colText, Bold: true}
			if sp.Just {
				l.Right, l.Color = "PRONTO", colBad
			} else {
				l.Right = mmss(sp.Left)
				if sp.Left < 30 {
					l.Color = colGold
				}
			}
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return &OWidget{ID: "spells", Key: "spells", Icons: true, Locked: o.Spells.Locked, X: o.Spells.X, Y: o.Spells.Y, Anchor: "center",
		Title: "INCANTESIMI NEMICI", Accent: colBad, Width: 230, Lines: lines}
}
