package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// Session is the stream scoreboard behind the /overlay/timer, /overlay/completed
// and /overlay/lives browser sources: levels completed, lives and the session timer.
type Session struct {
	Completed int      `json:"completed"`
	Done      []string `json:"done"` // request IDs checked as completed
	Lives     int      `json:"lives"`
	LivesMax  int      `json:"livesMax"`
	Running   bool     `json:"running"`
	StartedAt int64    `json:"startedAt"` // unix ms when the running stretch began
	BankedMs  int64    `json:"bankedMs"`  // time from earlier stretches (before a pause)
	Now       int64    `json:"now"`       // bot clock when this was sent
}

type SessionStore struct {
	mu   sync.Mutex
	path string
	s    Session
}

func NewSessionStore(path string) *SessionStore {
	st := &SessionStore{path: path, s: Session{Lives: 3, LivesMax: 3}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st.s)
	}
	return st
}

func (st *SessionStore) Get() Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := st.s
	s.Done = slices.Clone(st.s.Done)
	if s.Done == nil {
		s.Done = []string{}
	}
	s.Now = time.Now().UnixMilli()
	return s
}

func sessClamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

// sessionAction applies one session action and returns the message for the toast.
func (b *Bot) sessionAction(a actionReq) string {
	now := time.Now().UnixMilli()
	msg := ""
	st := b.session
	st.mu.Lock()
	s := &st.s
	before := *s
	switch a.Action {
	case "sessionStart":
		if !s.Running {
			s.Running, s.StartedAt = true, now
		}
	case "sessionPause":
		if s.Running {
			s.BankedMs += now - s.StartedAt
			s.Running = false
		}
	case "sessionResetTimer":
		s.Running, s.StartedAt, s.BankedMs = false, 0, 0
		msg = "Session timer reset"
	case "sessionNew":
		*s = Session{Lives: s.LivesMax, LivesMax: s.LivesMax}
		msg = "New session: timer, levels completed and lives are reset"
	case "completedAdd":
		s.Completed += a.To
	case "completedSet":
		s.Completed = a.To
	case "livesAdd":
		s.Lives += a.To
		if s.Lives > s.LivesMax {
			s.LivesMax = s.Lives
		}
	case "livesSet": // the starting amount; refills
		s.LivesMax = sessClamp(a.To, 1, 99)
		s.Lives = s.LivesMax
		msg = fmt.Sprintf("Lives set to %d", s.LivesMax)
	case "markDone":
		i := slices.Index(s.Done, a.ID)
		if a.Value && i < 0 && a.ID != "" {
			s.Done = append(s.Done, a.ID)
			s.Completed++
		} else if !a.Value && i >= 0 {
			s.Done = slices.Delete(s.Done, i, i+1)
			s.Completed--
		}
	}
	s.Completed = sessClamp(s.Completed, 0, 99999)
	s.LivesMax = sessClamp(s.LivesMax, 1, 99)
	s.Lives = sessClamp(s.Lives, 0, s.LivesMax)
	if len(s.Done) > 500 {
		s.Done = s.Done[len(s.Done)-500:]
	}
	snap := *s
	st.mu.Unlock()
	if err := saveJSONAtomic(st.path, snap); err != nil {
		b.logActivity("error", "", "Couldn't save session.json: "+err.Error())
	}
	b.stateChanged()
	// the moments the Effects page can dress up
	switch a.Action {
	case "completedAdd", "markDone":
		if snap.Completed > before.Completed {
			b.fireFX("complete", "completed")
		}
	case "livesAdd":
		if snap.Lives < before.Lives {
			b.fireFX("lifeLost", "lives")
		} else if snap.Lives > before.Lives {
			b.fireFX("lifeGained", "lives")
		}
	case "sessionStart":
		if snap.Running && !before.Running {
			b.fireFX("timerStart", "timer")
		}
	}
	return msg
}

// markCurrentDone is the "mark completed" hotkey.
func (b *Bot) markCurrentDone() {
	cur := b.currentRequest()
	if cur == nil {
		return
	}
	b.sessionAction(actionReq{Action: "markDone", ID: cur.ID, Value: true})
	b.logActivity("action", "local", fmt.Sprintf("Marked %s completed (%d this session)", cur.Level.Name, b.session.Get().Completed))
}
