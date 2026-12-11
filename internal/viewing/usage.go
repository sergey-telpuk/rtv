// Package viewing keeps the app-side picture of how the TV is used: whether it answered recently
// (the TV does not report its state) and which videos were started from the app.
package viewing

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const (
	usageFile       = "usage.json"
	minutesPerDay   = 24 * 60
	keepDays        = 35
	probeTimeout    = 1500 * time.Millisecond
	DefaultInterval = time.Minute
)

type dayBits struct {
	// On has a bit for every minute of the UTC day in which the TV answered.
	On []byte `json:"on"`
	// Checked has a bit for every minute in which a check ran at all.
	Checked []byte `json:"checked"`
}

func newDay() *dayBits {
	return &dayBits{On: make([]byte, minutesPerDay/8), Checked: make([]byte, minutesPerDay/8)}
}

type usageDisk struct {
	Days         map[string]*dayBits `json:"days"`
	LastLaunchMs int64               `json:"lastYoutubeLaunchMs"`
	LastCheckMs  int64               `json:"lastCheckMs"`
	OnNow        bool                `json:"onNow"`
}

// Usage stores TV reachability samples per UTC day, one bit per minute.
type Usage struct {
	path string
	mu   sync.Mutex
	d    usageDisk
}

// OpenUsage loads the samples from dir.
func OpenUsage(dir string) *Usage {
	u := &Usage{path: filepath.Join(dir, usageFile), d: usageDisk{Days: map[string]*dayBits{}}}
	if data, err := os.ReadFile(u.path); err == nil {
		var disk usageDisk
		if json.Unmarshal(data, &disk) == nil && disk.Days != nil {
			for k, v := range disk.Days {
				if v == nil || len(v.On) != minutesPerDay/8 || len(v.Checked) != minutesPerDay/8 {
					delete(disk.Days, k)
				}
			}
			u.d = disk
		}
	}
	return u
}

func (u *Usage) saveLocked() {
	data, err := json.Marshal(u.d)
	if err != nil {
		return
	}
	tmp := u.path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, u.path)
	}
}

func setBit(b []byte, i int)      { b[i/8] |= 1 << (i % 8) }
func hasBit(b []byte, i int) bool { return b[i/8]&(1<<(i%8)) != 0 }

// Record stores one check made at t.
func (u *Usage) Record(t time.Time, on bool) {
	t = t.UTC()
	key := t.Format("2006-01-02")
	idx := t.Hour()*60 + t.Minute()
	u.mu.Lock()
	defer u.mu.Unlock()
	day := u.d.Days[key]
	if day == nil {
		day = newDay()
		u.d.Days[key] = day
	}
	setBit(day.Checked, idx)
	if on {
		setBit(day.On, idx)
	}
	u.d.LastCheckMs = t.UnixMilli()
	u.d.OnNow = on
	if len(u.d.Days) > keepDays {
		cutoff := t.AddDate(0, 0, -keepDays).Format("2006-01-02")
		for k := range u.d.Days {
			if k < cutoff {
				delete(u.d.Days, k)
			}
		}
	}
	u.saveLocked()
}

// NoteLaunch remembers when YouTube was last started from the app.
func (u *Usage) NoteLaunch(t time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.d.LastLaunchMs = t.UnixMilli()
	u.saveLocked()
}

// Summary is the answer of GET /api/usage.
type Summary struct {
	TodayMinutes int    `json:"todayMinutes"`
	WeekMinutes  int    `json:"weekMinutes"`
	LastLaunchAt int64  `json:"lastYoutubeLaunchAt"`
	LastCheckAt  int64  `json:"lastCheckAt"`
	OnNow        bool   `json:"onNow"`
	Note         string `json:"note"`
}

// UsageNote is shown next to the numbers.
const UsageNote = "The TV does not report its state, so the app checks about once a minute that it answers on the network. " +
	"Android may pause these checks while the app is closed, so the totals can be lower than the real viewing time."

// Summarize counts the minutes the TV answered today and over the last 7 days, in the viewer's
// time zone (tzMinutes east of UTC).
func (u *Usage) Summarize(now time.Time, tzMinutes int) Summary {
	u.mu.Lock()
	defer u.mu.Unlock()
	local := now.UTC().Add(time.Duration(tzMinutes) * time.Minute)
	todayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	weekStart := todayStart.AddDate(0, 0, -6)
	s := Summary{LastLaunchAt: u.d.LastLaunchMs, LastCheckAt: u.d.LastCheckMs, OnNow: u.d.OnNow, Note: UsageNote}
	// Local days overlap two UTC days, so walk the UTC days around the window.
	for d := weekStart.AddDate(0, 0, -1); !d.After(todayStart.AddDate(0, 0, 1)); d = d.AddDate(0, 0, 1) {
		day := u.d.Days[d.Format("2006-01-02")]
		if day == nil {
			continue
		}
		for i := 0; i < minutesPerDay; i++ {
			if !hasBit(day.On, i) {
				continue
			}
			// d is the UTC day start; shift into local time.
			lm := d.Add(time.Duration(i)*time.Minute + time.Duration(tzMinutes)*time.Minute)
			if lm.Before(weekStart) || !lm.Before(todayStart.AddDate(0, 0, 1)) {
				continue
			}
			s.WeekMinutes++
			if !lm.Before(todayStart) {
				s.TodayMinutes++
			}
		}
	}
	return s
}

// FirstOffAfter returns the first minute after startMs (up to untilMs) in which a check ran and the TV
// did not answer.
func (u *Usage) FirstOffAfter(startMs, untilMs int64) (int64, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for ms := (startMs/60000 + 1) * 60000; ms <= untilMs; ms += 60000 {
		t := time.UnixMilli(ms).UTC()
		day := u.d.Days[t.Format("2006-01-02")]
		if day == nil {
			continue
		}
		idx := t.Hour()*60 + t.Minute()
		if hasBit(day.Checked, idx) && !hasBit(day.On, idx) {
			return ms, true
		}
	}
	return 0, false
}

// Target tells the sampler where to look: host and the TCP ports that mean "the TV is on".
type Target func() (host string, ports []int, ok bool)

// Sampler checks the TV on a schedule.
type Sampler struct {
	Usage    *Usage
	Target   Target
	Interval time.Duration
	Now      func() time.Time
}

// Sample runs one check and records it; it reports whether the TV answered.
func (s *Sampler) Sample(ctx context.Context) (bool, bool) {
	host, ports, ok := s.Target()
	if !ok {
		return false, false
	}
	on := false
	for _, p := range ports {
		d := net.Dialer{Timeout: probeTimeout}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err == nil {
			_ = conn.Close()
			on = true
			break
		}
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	s.Usage.Record(now(), on)
	return on, true
}

// Run samples until ctx ends.
func (s *Sampler) Run(ctx context.Context) {
	interval := s.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	s.Sample(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sample(ctx)
		}
	}
}
