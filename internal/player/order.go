package player

import (
	"math/rand/v2"
	"slices"

	"gramofon/internal/domain"
)

// historyKeep — сколько звучавших треков порядок помнит перед текущим:
// столько шагов доступно кнопке «предыдущий трек».
const historyKeep = 1000

// order — порядок перемешивания. Очередь играется раундами: в раунде каждая
// песня звучит один раз, когда прозвучали все — порядок перемешивается
// заново. Песня не повторяется, пока не пройдут остальные.
//
// ids — треки в том порядке, как они звучат: до pos — уже звучавшие (по ним
// идёт «предыдущий трек»), ids[pos] — текущий, после pos — будущие; из них
// первые front поставлены «Играть дальше» и звучат раньше прочих. Песни
// различаются по ID: один и тот же трек из двух каналов в раунде звучит раз.
type order struct {
	ids   []string
	pos   int
	front int
}

func (o *order) valid() bool { return o.pos >= 0 && o.pos < len(o.ids) }

// at — текущий ли это трек: порядок ведёт его.
func (o *order) at(id string) bool { return o.valid() && o.ids[o.pos] == id }

// done — раунд проигран: за текущим треком в порядке никого нет.
func (o *order) done() bool { return o.pos+1 >= len(o.ids) }

// next — трек, который зазвучит следом; только когда раунд не проигран.
func (o *order) next() string { return o.ids[o.pos+1] }

// start начинает новый раунд с трека cur: за ним — остальные песни очереди
// в случайном порядке.
func (o *order) start(q []domain.Track, cur string) {
	rest := slices.DeleteFunc(songs(q), func(id string) bool { return id == cur })
	o.ids = append(o.ids[:0], cur)
	o.ids = append(o.ids, rest...)
	o.pos, o.front = 0, 0
}

// extend начинает следующий раунд: за текущим — снова вся очередь в новом
// порядке; только что звучавшая песня не станет первой.
func (o *order) extend(q []domain.Track) {
	all := songs(q)
	if len(all) > 1 && all[0] == o.ids[o.pos] {
		all[0], all[1] = all[1], all[0]
	}
	o.ids = append(o.ids, all...)
}

// songs — все песни очереди по одному разу, в случайном порядке.
func songs(q []domain.Track) []string {
	all := make([]string, 0, len(q))
	seen := make(map[string]struct{}, len(q))
	for i := range q {
		if _, dup := seen[q[i].ID]; dup {
			continue
		}
		seen[q[i].ID] = struct{}{}
		all = append(all, q[i].ID)
	}
	rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	return all
}

// arrive подводит порядок к треку id, который становится текущим; false —
// порядок пуст. Следующий по порядку — порядок просто движется дальше;
// выбранный вручную — звучит сейчас, а не в свой черёд, остальное сохраняется.
func (o *order) arrive(id string) bool {
	switch {
	case !o.valid():
		return false
	case o.ids[o.pos] == id:
		return true // тот же трек заново
	case !o.done() && o.ids[o.pos+1] == id:
		o.pos++
		o.front = max(o.front-1, 0) // из «Играть дальше» один прозвучал
	default:
		rest := slices.Clone(o.ids[o.pos+1:])
		if i := slices.Index(rest, id); i >= 0 {
			if i < o.front {
				o.front--
			}
			rest = slices.Delete(rest, i, i+1) // в свой черёд он уже не понадобится
		}
		o.pos++
		o.ids = slices.Concat(o.ids[:o.pos:o.pos], []string{id}, rest)
	}
	o.trim()
	return true
}

// enqueue вводит добавленные в очередь треки в порядок: now — сразу за
// текущим («Играть дальше», новое — раньше стоявшего), иначе — в случайном
// месте до конца раунда, но после поставленных «Играть дальше».
func (o *order) enqueue(fresh []string, now bool) {
	if !o.valid() {
		return
	}
	rest := slices.Clone(o.ids[o.pos+1:])
	added := 0
	for _, id := range fresh {
		if slices.Contains(rest[:o.front+added], id) {
			continue // уже поставлен «Играть дальше»
		}
		at := added // новое «Играть дальше» встаёт раньше стоявшего
		if now {
			// В свой черёд этот трек уже не понадобится.
			if i := slices.Index(rest[at:], id); i >= 0 {
				rest = slices.Delete(rest, at+i, at+i+1)
			}
			added++
		} else {
			if slices.Contains(rest[o.front+added:], id) {
				continue // и так прозвучит в этом раунде
			}
			at = o.front + added + shuffleSpot(len(rest)-o.front-added)
		}
		rest = slices.Insert(rest, at, id)
	}
	o.ids = append(o.ids[:o.pos+1:o.pos+1], rest...)
	o.front += added
}

// shuffleSpot — случайное место среди n треков (включая самый конец).
func shuffleSpot(n int) int { return rand.IntN(n + 1) }

// back — трек, что звучал перед текущим; false — раньше текущего ничего не
// было. Вернувшийся трек звучит теперь сразу за текущим.
func (o *order) back() (string, bool) {
	if o.pos == 0 {
		return "", false
	}
	o.pos--
	o.front++
	return o.ids[o.pos], true
}

// trim оставляет от истории historyKeep треков, когда их стало вдвое больше.
func (o *order) trim() {
	if o.pos <= 2*historyKeep {
		return
	}
	o.ids = slices.Clone(o.ids[o.pos-historyKeep:])
	o.pos = historyKeep
}
