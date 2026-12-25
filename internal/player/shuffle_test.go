package player

import (
	"slices"
	"testing"
	"time"

	"gramofon/internal/domain"
)

func queue(ids ...string) []domain.Track {
	q := make([]domain.Track, len(ids))
	for i, id := range ids {
		q[i] = domain.Track{ID: id, DocID: int64(i + 1), Title: id, Duration: 2 * time.Second}
	}
	return q
}

func sortedCopy(s []string) []string {
	return slices.Sorted(slices.Values(slices.Clone(s)))
}

// TestOrderRound: раунд — текущий трек и все прочие песни очереди по одному
// разу, даже если одна песня встречается в очереди дважды.
func TestOrderRound(t *testing.T) {
	q := queue("d1", "d2", "d3", "d2", "d1", "d4")
	for range 20 {
		var o order
		o.start(q, "d2")
		if !o.at("d2") || o.done() {
			t.Fatalf("раунд должен начинаться с текущего трека и иметь продолжение: %+v", o)
		}
		if got, want := sortedCopy(o.ids[1:]), []string{"d1", "d3", "d4"}; !slices.Equal(got, want) {
			t.Errorf("за текущим идут %v, ожидались %v", got, want)
		}
	}
}

// TestOrderArrive: вперёд — по порядку; выбранный вручную звучит сейчас, не
// теряя остального порядка; назад — по пройденному пути.
func TestOrderArrive(t *testing.T) {
	q := queue("d1", "d2", "d3", "d4", "d5")
	var o order
	o.start(q, "d1")
	all := sortedCopy(o.ids)

	next := o.next()
	if !o.arrive(next) || !o.at(next) || o.pos != 1 {
		t.Fatalf("следующий по порядку должен становиться текущим: %+v", o)
	}
	if !o.arrive(next) || o.pos != 1 {
		t.Fatalf("перезапуск текущего трека не должен двигать порядок: %+v", o)
	}

	// Трек, которому черед дошёл бы только в конце раунда, выбрали вручную.
	last := o.ids[len(o.ids)-1]
	visited := slices.Clone(o.ids[:o.pos+1])
	if !o.arrive(last) || !o.at(last) {
		t.Fatalf("выбранный трек должен звучать сейчас: %+v", o)
	}
	if got := sortedCopy(o.ids); !slices.Equal(got, all) {
		t.Errorf("при переходе песня потерялась или задвоилась: %v", got)
	}
	if slices.Contains(o.ids[o.pos+1:], last) {
		t.Errorf("выбранный трек не должен звучать в свой черёд ещё раз: %v", o.ids)
	}
	if !slices.Equal(o.ids[:o.pos], visited) {
		t.Errorf("история должна сохраниться: %v, было %v", o.ids[:o.pos], visited)
	}

	visited = slices.Clone(o.ids[:o.pos+1])
	for !o.done() { // остаток раунда — без потерь и повторов
		id := o.next()
		o.arrive(id)
		visited = append(visited, id)
	}
	if len(slices.Compact(sortedCopy(visited))) != len(q) {
		t.Errorf("за раунд прозвучало %v, в очереди %d разных песен", visited, len(q))
	}
	if _, ok := o.back(); !ok {
		t.Error("«назад» должен возвращать к пройденному треку")
	}
}

// TestOrderExtend: новый раунд — снова вся очередь, и только что звучавшая
// песня не идёт первой.
func TestOrderExtend(t *testing.T) {
	q := queue("d1", "d2", "d3", "d4")
	for range 20 {
		var o order
		o.start(q, "d1")
		history := slices.Clone(o.ids)
		for !o.done() {
			o.arrive(o.next())
		}
		last := o.ids[o.pos]
		o.extend(q)
		if o.done() {
			t.Fatal("после проигранного раунда должен начаться следующий")
		}
		if o.next() == last {
			t.Errorf("на стыке раундов песня %s повторилась подряд", last)
		}
		if got, want := sortedCopy(o.ids[o.pos+1:]), []string{"d1", "d2", "d3", "d4"}; !slices.Equal(got, want) {
			t.Errorf("новый раунд: %v, ожидалась вся очередь %v", got, want)
		}
		if !slices.Equal(o.ids[:len(history)], history) {
			t.Error("начать следующий раунд — не значит потерять историю")
		}
	}
}

// TestOrderEnqueue: «Играть дальше» звучит сразу за текущим — новое раньше
// стоявшего; добавленное в конец очереди встаёт в раунд один раз и не
// опережает поставленное «Играть дальше».
func TestOrderEnqueue(t *testing.T) {
	q := queue("d1", "d2", "d3")
	for range 20 {
		var o order
		o.start(q, "d1")
		o.enqueue([]string{"x1"}, true)
		o.enqueue([]string{"x2"}, true)
		if o.next() != "x2" || o.ids[o.pos+2] != "x1" {
			t.Fatalf("«Играть дальше»: за текущим %v, ожидались x2, x1", o.ids[o.pos+1:])
		}
		o.enqueue([]string{"x2"}, true) // уже стоит — вторым таким же не станет
		if len(o.ids) != 5 {
			t.Fatalf("повторно добавленный трек продублировался: %v", o.ids)
		}
		o.enqueue([]string{"y1", "d3"}, false)
		if o.next() != "x2" {
			t.Errorf("добавленное в конец очереди опередило «Играть дальше»: %v", o.ids)
		}
		for _, id := range []string{"y1", "d3", "x1"} {
			n := slices.Index(o.ids[o.pos+1:], id)
			if n < 0 || slices.Contains(o.ids[o.pos+2+n:], id) {
				t.Errorf("%s должен встречаться в раунде один раз: %v", id, o.ids)
			}
		}
		// Поставленное «Играть дальше» звучит, остальное — за ним.
		o.arrive(o.next())
		if !o.at("x2") || o.next() != "x1" {
			t.Errorf("за x2 должен звучать x1: %+v", o)
		}
		o.arrive(o.next())
		if o.next() == "x1" {
			t.Errorf("прозвучавшее «Играть дальше» не должно повторяться: %v", o.ids)
		}
	}
}

// TestOrderBackAndForth: «назад» возвращает по пройденному пути, «вперёд» —
// обратно по нему же.
func TestOrderBackAndForth(t *testing.T) {
	q := queue("d1", "d2", "d3", "d4", "d5")
	var o order
	o.start(q, "d1")
	o.arrive(o.next())
	o.arrive(o.next())
	here := o.ids[o.pos]
	ahead := o.next()
	if _, ok := o.back(); !ok {
		t.Fatal("«назад» должен работать")
	}
	if _, ok := o.back(); !ok {
		t.Fatal("«назад» должен работать")
	}
	o.arrive(o.next())
	o.arrive(o.next())
	if !o.at(here) || o.next() != ahead {
		t.Errorf("вперёд должен возвращать туда, где были: %+v (ожидалось %s, затем %s)", o, here, ahead)
	}
	if _, ok := o.back(); !ok {
		t.Error("история не должна теряться")
	}
	o.back()
	o.back()
	o.back()
	if _, ok := o.back(); ok {
		t.Error("в начале истории «назад» должен отказывать")
	}
}

// TestOrderHistoryTrim: длинная история обрезается, не теряя текущий трек.
func TestOrderHistoryTrim(t *testing.T) {
	q := queue("d1", "d2", "d3")
	var o order
	o.start(q, "d1")
	for range 2*historyKeep + 5 {
		if o.done() {
			o.extend(q)
		}
		o.arrive(o.next())
	}
	// История обрезана, когда переросла вдвое, — и снова выросла на четыре шага.
	if o.pos != historyKeep+4 || !o.at(o.ids[o.pos]) || o.pos >= len(o.ids) {
		t.Fatalf("история: pos %d из %d", o.pos, len(o.ids))
	}
	if id, ok := o.back(); !ok || !o.at(id) {
		t.Error("«назад» должен работать и после обрезки истории")
	}
}

// ---- Контроллер -----------------------------------------------------------

// endTrack дослушивает текущий трек и ждёт следующего; вернувшееся состояние
// Stopped, если играть больше нечего.
func endTrack(t *testing.T, c *Controller, out *fakeOutput) Status {
	t.Helper()
	out.mu.Lock()
	before := out.sources
	out.mu.Unlock()
	out.finish(nil)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		s := c.Status()
		out.mu.Lock()
		moved := out.sources > before
		out.mu.Unlock()
		if s.State == Stopped {
			return s
		}
		if s.State == Playing && moved {
			return s
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("трек не закончился: %+v", c.Status())
	return Status{}
}

// endTrackGapless — то же, но следующий трек непременно приготовлен заранее:
// устройство переходит к нему без паузы.
func endTrackGapless(t *testing.T, c *Controller, out *fakeOutput) Status {
	t.Helper()
	waitQueued(t, out)
	return endTrack(t, c, out)
}

func unique(ids []string) int { return len(slices.Compact(sortedCopy(ids))) }

// TestShuffleRoundNoRepeats: за раунд звучит вся очередь — по одному разу,
// на обычном переходе и на бесшовном; затем очередь останавливается.
func TestShuffleRoundNoRepeats(t *testing.T) {
	for _, gapless := range []bool{false, true} {
		for range 12 {
			c, out := newPlayer(t, &fakeFetcher{})
			c.SetShuffle(true)
			c.Play(tracks(8), 0)
			waitState(t, c, Playing)
			heard := []string{c.Status().Track.ID}
			for range 7 {
				var s Status
				if gapless {
					s = endTrackGapless(t, c, out)
				} else {
					s = endTrack(t, c, out)
				}
				heard = append(heard, s.Track.ID)
			}
			if unique(heard) != 8 {
				t.Errorf("(бесшовно: %v) за раунд прозвучали %v — с повторами", gapless, heard)
			}
			if s := endTrack(t, c, out); s.State != Stopped {
				t.Errorf("(бесшовно: %v) после раунда %+v, ожидалась остановка", gapless, s.State)
			}
		}
	}
}

// TestShuffleRepeatAllRounds: с повтором очереди раунды идут один за другим,
// и на стыке раундов песня не повторяется подряд.
func TestShuffleRepeatAllRounds(t *testing.T) {
	for range 6 {
		c, out := newPlayer(t, &fakeFetcher{})
		c.SetShuffle(true)
		c.SetRepeat(RepeatAll)
		c.Play(tracks(6), 0)
		waitState(t, c, Playing)
		heard := []string{c.Status().Track.ID}
		for range 17 {
			heard = append(heard, endTrack(t, c, out).Track.ID)
		}
		for r := range 3 {
			if n := unique(heard[r*6 : (r+1)*6]); n != 6 {
				t.Errorf("раунд %d: %d разных песен из 6 — %v", r+1, n, heard)
			}
		}
		for i := 1; i < len(heard); i++ {
			if heard[i] == heard[i-1] {
				t.Errorf("песня %s повторилась подряд: %v", heard[i], heard)
			}
		}
	}
}

// TestShuffleNextStartsNewRound: кнопка «далее» работает и в конце раунда —
// начинается новый, не с той же песни.
func TestShuffleNextStartsNewRound(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetShuffle(true)
	c.Play(tracks(5), 0)
	waitState(t, c, Playing)
	for range 4 {
		endTrack(t, c, out)
	}
	last := c.Status().Track.ID
	c.Next()
	if s := waitState(t, c, Playing); s.Track.ID == last {
		t.Errorf("новый раунд начался с только что звучавшей песни %s", last)
	}
}

// TestShuffleQueueJump: трек, выбранный в очереди, звучит сейчас; «назад»
// возвращает к прежнему, «вперёд» — обратно; дальше звучит всё, что ещё не
// звучало, и раунд заканчивается.
func TestShuffleQueueJump(t *testing.T) {
	for range 10 {
		c, out := newPlayer(t, &fakeFetcher{})
		q := tracks(7)
		c.SetShuffle(true)
		c.Play(q, 0)
		waitState(t, c, Playing)
		heard := []string{c.Status().Track.ID}
		for range 2 {
			heard = append(heard, endTrack(t, c, out).Track.ID)
		}
		// Пользователь выбрал в очереди трек, который в этом раунде ещё не звучал.
		at := slices.IndexFunc(q, func(t domain.Track) bool { return !slices.Contains(heard, t.ID) })
		picked := q[at].ID
		c.Play(q, at)
		if s := waitState(t, c, Playing); s.Track.ID != picked {
			t.Fatalf("играет %s, ожидался выбранный %s", s.Track.ID, picked)
		}
		c.Prev()
		if s := waitState(t, c, Playing); s.Track.ID != heard[2] {
			t.Fatalf("«назад» после перехода: %s, ожидался %s (путь %v, порядок %+v)", s.Track.ID, heard[2], heard, c.order)
		}
		c.Next()
		if s := waitState(t, c, Playing); s.Track.ID != picked {
			t.Fatalf("«вперёд» после перехода: %s, ожидался %s", s.Track.ID, picked)
		}
		heard = append(heard, picked)
		for len(heard) < 7 {
			heard = append(heard, endTrack(t, c, out).Track.ID)
		}
		if unique(heard) != 7 {
			t.Errorf("после перехода прозвучали %v — с повторами", heard)
		}
		if s := endTrack(t, c, out); s.State != Stopped {
			t.Errorf("после раунда %v, ожидалась остановка (путь %v, порядок %+v)", s.State, heard, c.order)
		}
		c.Prev()
		if s := waitState(t, c, Playing); s.Track.ID != heard[5] {
			t.Errorf("«назад» от остановки: %s, ожидался %s (путь %v, порядок %+v)", s.Track.ID, heard[5], heard, c.order)
		}
	}
}

// TestShufflePickedAgainIsUsersChoice: трек, выбранный вручную, звучит, даже
// если он уже звучал в раунде, — а остальные не повторяются.
func TestShufflePickedAgainIsUsersChoice(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	q := tracks(6)
	c.SetShuffle(true)
	c.Play(q, 0)
	waitState(t, c, Playing)
	first := c.Status().Track.ID
	heard := []string{first}
	for range 2 {
		heard = append(heard, endTrack(t, c, out).Track.ID)
	}
	at := slices.IndexFunc(q, func(t domain.Track) bool { return t.ID == first })
	c.Play(q, at) // пользователь вернулся к уже звучавшему
	if s := waitState(t, c, Playing); s.Track.ID != first {
		t.Fatalf("играет %s, ожидался выбранный %s", s.Track.ID, first)
	}
	heard = append(heard, first)
	for {
		s := endTrack(t, c, out)
		if s.State == Stopped {
			break
		}
		if slices.Contains(heard[3:], s.Track.ID) {
			t.Fatalf("после ручного выбора песня %s повторилась: %v", s.Track.ID, heard)
		}
		heard = append(heard, s.Track.ID)
	}
	if unique(heard) != 6 {
		t.Errorf("за раунд %v: ожидалось шесть разных песен", heard)
	}
}

// TestShufflePrevNextFollowOrder: «назад» и «вперёд» ходят по одному пути.
func TestShufflePrevNextFollowOrder(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetShuffle(true)
	c.Play(tracks(6), 0)
	waitState(t, c, Playing)
	path := []string{c.Status().Track.ID}
	for range 3 {
		path = append(path, endTrack(t, c, out).Track.ID)
	}
	c.Prev()
	if s := waitState(t, c, Playing); s.Track.ID != path[2] {
		t.Fatalf("«назад»: %s, ожидался %s", s.Track.ID, path[2])
	}
	c.Prev()
	if s := waitState(t, c, Playing); s.Track.ID != path[1] {
		t.Errorf("«назад» ещё раз: %s, ожидался %s", s.Track.ID, path[1])
	}
	c.Next()
	if s := waitState(t, c, Playing); s.Track.ID != path[2] {
		t.Errorf("«вперёд»: %s, ожидался %s", s.Track.ID, path[2])
	}
	c.Next()
	if s := waitState(t, c, Playing); s.Track.ID != path[3] {
		t.Errorf("«вперёд» ещё раз: %s, ожидался %s", s.Track.ID, path[3])
	}
}

// TestShufflePlayNext: «Играть дальше» звучит сразу за текущим и в
// перемешивании.
func TestShufflePlayNext(t *testing.T) {
	for range 8 {
		c, out := newPlayer(t, &fakeFetcher{})
		q := tracks(6)
		c.SetShuffle(true)
		c.Play(q, 0)
		waitState(t, c, Playing)
		c.PlayNext([]domain.Track{q[3], q[4]})
		if s := endTrack(t, c, out); s.Track.ID != "d4" {
			t.Fatalf("за текущим зазвучал %s, а поставлен d4", s.Track.ID)
		}
		if s := endTrack(t, c, out); s.Track.ID != "d5" {
			t.Errorf("дальше зазвучал %s, ожидался d5", s.Track.ID)
		}
	}
}

// TestShuffleAddToQueue: добавленный в конец очереди трек звучит в этом же
// раунде — один раз.
func TestShuffleAddToQueue(t *testing.T) {
	for range 8 {
		c, out := newPlayer(t, &fakeFetcher{})
		c.SetShuffle(true)
		c.Play(tracks(5), 0)
		waitState(t, c, Playing)
		c.AddToQueue(queue("d9"))
		heard := []string{c.Status().Track.ID}
		for len(heard) < 6 {
			heard = append(heard, endTrack(t, c, out).Track.ID)
		}
		if unique(heard) != 6 {
			t.Errorf("добавленный трек потерялся или повторился: %v", heard)
		}
		if s := endTrack(t, c, out); s.State != Stopped {
			t.Errorf("после раунда %+v, ожидалась остановка", s.State)
		}
	}
}

// TestShuffleTurnedOnMidQueue: включённое посреди очереди перемешивание
// начинает раунд с текущего трека.
func TestShuffleTurnedOnMidQueue(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(6), 2)
	waitState(t, c, Playing)
	c.SetShuffle(true)
	heard := []string{c.Status().Track.ID}
	for range 5 {
		heard = append(heard, endTrack(t, c, out).Track.ID)
	}
	if heard[0] != "d3" || unique(heard) != 6 {
		t.Errorf("раунд после включения: %v", heard)
	}
	if s := endTrack(t, c, out); s.State != Stopped {
		t.Errorf("после раунда %+v, ожидалась остановка", s.State)
	}
}

// TestShuffleDuplicatesOnce: одна песня, встречающаяся в очереди дважды, за
// раунд звучит один раз.
func TestShuffleDuplicatesOnce(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetShuffle(true)
	c.Play(queue("d1", "d2", "d1", "d3"), 0)
	waitState(t, c, Playing)
	heard := []string{c.Status().Track.ID}
	for range 2 {
		heard = append(heard, endTrack(t, c, out).Track.ID)
	}
	if unique(heard) != 3 {
		t.Errorf("за раунд %v, ожидалось три разных песни", heard)
	}
	if s := endTrack(t, c, out); s.State != Stopped {
		t.Errorf("четвёртым зазвучал %s: песня не должна повторяться в раунде", s.Track.ID)
	}
}

// TestShuffleSingleSongRepeatAll: в очереди одна песня — с повтором очереди
// она и звучит снова.
func TestShuffleSingleSongRepeatAll(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetShuffle(true)
	c.SetRepeat(RepeatAll)
	c.Play(tracks(1), 0)
	waitState(t, c, Playing)
	for range 3 {
		if s := endTrack(t, c, out); s.State != Playing || s.Index != 0 {
			t.Fatalf("единственная песня должна звучать снова: %+v", s)
		}
	}
}
