package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	mrand "math/rand/v2"
	"os"
	"strings"
	"sync"
	"time"
)

// Request is one level in the queue (or in history once it has been played).
type Request struct {
	ID        string    `json:"id"`
	Level     Level     `json:"level"`
	Platform  string    `json:"platform"` // twitch | youtube | local
	UserID    string    `json:"userId"`
	UserName  string    `json:"userName"`
	Note      string    `json:"note,omitempty"`
	AddedAt   time.Time `json:"addedAt"`
	StartedAt time.Time `json:"startedAt,omitempty"` // when it became the current level
}

func (r *Request) userKey() string { return r.Platform + ":" + strings.ToLower(r.UserID) }

type QueueState struct {
	Open    bool       `json:"open"`
	Random  bool       `json:"random"`
	Silent  bool       `json:"silent"`
	Current *Request   `json:"current"`
	Queue   []*Request `json:"queue"`
	History []*Request `json:"history"` // newest first
}

const maxHistory = 300

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (q *QueueState) indexOf(id string) int {
	for i, r := range q.Queue {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// findLevel returns the 1-based queue position of a level, 0 if it is the current
// level, or -1 if it is nowhere.
func (q *QueueState) findLevel(levelID int64) int {
	if q.Current != nil && q.Current.Level.ID == levelID {
		return 0
	}
	for i, r := range q.Queue {
		if r.Level.ID == levelID {
			return i + 1
		}
	}
	return -1
}

func (q *QueueState) userRequests(userKey string) []int { // 0-based indexes
	var out []int
	for i, r := range q.Queue {
		if r.userKey() == userKey {
			out = append(out, i)
		}
	}
	return out
}

func (q *QueueState) pushHistory(r *Request) {
	if r == nil {
		return
	}
	q.History = append([]*Request{r}, q.History...)
	if len(q.History) > maxHistory {
		q.History = q.History[:maxHistory]
	}
}

// advance moves the current level to history and makes the next one current.
func (q *QueueState) advance() *Request {
	q.pushHistory(q.Current)
	q.Current = nil
	if len(q.Queue) == 0 {
		return nil
	}
	i := 0
	if q.Random && len(q.Queue) > 1 {
		i = mrand.IntN(len(q.Queue))
	}
	r := q.Queue[i]
	q.Queue = append(q.Queue[:i], q.Queue[i+1:]...)
	r.StartedAt = time.Now()
	q.Current = r
	return r
}

// back undoes the last advance: the current level goes back to the front of the
// queue and the most recently played level becomes current again.
func (q *QueueState) back() *Request {
	if len(q.History) == 0 {
		return nil
	}
	if q.Current != nil {
		q.Current.StartedAt = time.Time{}
		q.Queue = append([]*Request{q.Current}, q.Queue...)
	}
	q.Current = q.History[0]
	q.History = q.History[1:]
	q.Current.StartedAt = time.Now()
	return q.Current
}

func (q *QueueState) playNow(id string) *Request {
	i := q.indexOf(id)
	if i < 0 {
		return nil
	}
	r := q.Queue[i]
	q.Queue = append(q.Queue[:i], q.Queue[i+1:]...)
	q.pushHistory(q.Current)
	r.StartedAt = time.Now()
	q.Current = r
	return r
}

func (q *QueueState) remove(id string) *Request {
	if q.Current != nil && q.Current.ID == id {
		r := q.Current
		q.Current = nil
		return r
	}
	i := q.indexOf(id)
	if i < 0 {
		return nil
	}
	r := q.Queue[i]
	q.Queue = append(q.Queue[:i], q.Queue[i+1:]...)
	return r
}

func (q *QueueState) move(id string, to int) bool {
	i := q.indexOf(id)
	if i < 0 {
		return false
	}
	if to < 0 {
		to = 0
	}
	if to >= len(q.Queue) {
		to = len(q.Queue) - 1
	}
	r := q.Queue[i]
	q.Queue = append(q.Queue[:i], q.Queue[i+1:]...)
	q.Queue = append(q.Queue[:to], append([]*Request{r}, q.Queue[to:]...)...)
	return true
}

func (q *QueueState) swap(a, b int) bool {
	if a < 0 || b < 0 || a >= len(q.Queue) || b >= len(q.Queue) {
		return false
	}
	q.Queue[a], q.Queue[b] = q.Queue[b], q.Queue[a]
	return true
}

func (q *QueueState) shuffle() {
	mrand.Shuffle(len(q.Queue), func(i, j int) { q.Queue[i], q.Queue[j] = q.Queue[j], q.Queue[i] })
}

// playedWithin reports whether a level was played (became current) in the window.
func (q *QueueState) playedWithin(levelID int64, window time.Duration) bool {
	if window <= 0 {
		return false
	}
	cut := time.Now().Add(-window)
	for _, r := range q.History {
		if r.StartedAt.Before(cut) {
			break // history is newest first
		}
		if r.Level.ID == levelID {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Store: thread-safe wrapper with debounced persistence.
// ---------------------------------------------------------------------------

type Store struct {
	mu       sync.Mutex
	s        QueueState
	path     string
	saveMu   sync.Mutex
	timer    *time.Timer
	onChange func()
}

func NewStore(path string) *Store {
	st := &Store{path: path, s: QueueState{Open: true}}
	if b, err := os.ReadFile(path); err == nil {
		var s QueueState
		if json.Unmarshal(b, &s) == nil {
			st.s = s
		}
	}
	return st
}

// Update runs fn with the state locked, then persists and notifies listeners.
func (st *Store) Update(fn func(q *QueueState)) {
	st.mu.Lock()
	fn(&st.s)
	st.mu.Unlock()
	st.scheduleSave()
	if st.onChange != nil {
		st.onChange()
	}
}

// UpdateIf is like Update but only persists/notifies when fn reports a change.
func (st *Store) UpdateIf(fn func(q *QueueState) bool) bool {
	st.mu.Lock()
	changed := fn(&st.s)
	st.mu.Unlock()
	if changed {
		st.scheduleSave()
		if st.onChange != nil {
			st.onChange()
		}
	}
	return changed
}

// View runs fn with the state locked, read-only by convention.
func (st *Store) View(fn func(q *QueueState)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	fn(&st.s)
}

func (st *Store) snapshot() QueueState {
	st.mu.Lock()
	defer st.mu.Unlock()
	b, _ := json.Marshal(st.s)
	var c QueueState
	_ = json.Unmarshal(b, &c)
	return c
}

func (st *Store) scheduleSave() {
	st.saveMu.Lock()
	defer st.saveMu.Unlock()
	if st.timer != nil {
		st.timer.Stop()
	}
	st.timer = time.AfterFunc(300*time.Millisecond, func() { _ = st.Flush() })
}

func (st *Store) Flush() error {
	st.mu.Lock()
	b, err := json.MarshalIndent(st.s, "", "  ")
	st.mu.Unlock()
	if err != nil {
		return err
	}
	var v json.RawMessage = b
	return saveJSONAtomic(st.path, v)
}
