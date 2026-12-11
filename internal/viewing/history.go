package viewing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	historyFile     = "history.json"
	maxEntries      = 1000
	unknownLengthMs = int64(60 * 60 * 1000)
	hardCapMs       = int64(4 * 60 * 60 * 1000)
)

// Entry kinds.
const (
	KindVideo = "video"
	// KindApp is any other launch from the app; it only ends the estimate of the previous video.
	KindApp = "app"
	// KindStop is a viewing timer that ran out.
	KindStop = "stop"
)

// Entry is one thing the app started on the TV.
type Entry struct {
	Kind        string `json:"kind"`
	VideoID     string `json:"videoId,omitempty"`
	Title       string `json:"title,omitempty"`
	Channel     string `json:"channel,omitempty"`
	Thumbnail   string `json:"thumbnail,omitempty"`
	DurationSec int    `json:"durationSec,omitempty"`
	StartedAtMs int64  `json:"startedAtMs"`
}

// History is the list of launches, kept in the data directory.
type History struct {
	path    string
	mu      sync.Mutex
	entries []Entry
}

// OpenHistory loads the history from dir.
func OpenHistory(dir string) *History {
	h := &History{path: filepath.Join(dir, historyFile)}
	if data, err := os.ReadFile(h.path); err == nil {
		_ = json.Unmarshal(data, &h.entries)
	}
	return h
}

func (h *History) saveLocked() {
	data, err := json.Marshal(h.entries)
	if err != nil {
		return
	}
	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, h.path)
	}
}

// Add appends an entry.
func (h *History) Add(e Entry) {
	if e.Kind == "" {
		e.Kind = KindVideo
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, e)
	if len(h.entries) > maxEntries {
		h.entries = append([]Entry(nil), h.entries[len(h.entries)-maxEntries:]...)
	}
	h.saveLocked()
}

// Clear removes everything.
func (h *History) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = nil
	h.saveLocked()
}

// View is a video with its estimated watched time.
type View struct {
	VideoID     string `json:"videoId"`
	Title       string `json:"title"`
	Channel     string `json:"channel,omitempty"`
	Thumbnail   string `json:"thumbnail,omitempty"`
	DurationSec int    `json:"durationSec,omitempty"`
	StartedAtMs int64  `json:"startedAtMs"`
	WatchedSec  int    `json:"watchedSec"`
	// EndedBy says why the estimate stops: next-launch, tv-off, length, timer or now.
	EndedBy string `json:"endedBy"`
}

// Day is the estimated viewing total of one local day.
type Day struct {
	Day        string `json:"day"`
	TotalSec   int    `json:"totalSec"`
	VideoCount int    `json:"videos"`
}

// Report is the answer of GET /api/history.
type Report struct {
	Entries []View `json:"entries"`
	Days    []Day  `json:"days"`
	Note    string `json:"note"`
}

// HistoryNote is shown with the list.
const HistoryNote = "Only videos started from this app are listed. Videos picked on the TV itself, or played automatically after the one " +
	"you started, are not tracked. Watched times are estimates: until the next launch from the app, the TV going off, " +
	"or the end of the video."

// Report builds the list, newest first, with the estimated watched time of every video.
func (h *History) Report(u *Usage, now time.Time, tzMinutes int) Report {
	h.mu.Lock()
	entries := append([]Entry(nil), h.entries...)
	h.mu.Unlock()
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].StartedAtMs < entries[j].StartedAtMs })
	nowMs := now.UnixMilli()

	var views []View
	for i, e := range entries {
		if e.Kind != KindVideo {
			continue
		}
		end, by := nowMs, "now"
		consider := func(ms int64, why string) {
			if ms < end {
				end, by = ms, why
			}
		}
		for _, next := range entries[i+1:] {
			if next.StartedAtMs > e.StartedAtMs {
				if next.Kind == KindStop {
					consider(next.StartedAtMs, "timer")
				} else {
					consider(next.StartedAtMs, "next-launch")
				}
				break
			}
		}
		capMs, capBy := unknownLengthMs, "length"
		if e.DurationSec > 0 {
			capMs = int64(e.DurationSec) * 1000
		}
		if capMs > hardCapMs {
			capMs = hardCapMs
		}
		consider(e.StartedAtMs+capMs, capBy)
		if off, ok := u.FirstOffAfter(e.StartedAtMs, end); ok {
			consider(off, "tv-off")
		}
		watched := (end - e.StartedAtMs) / 1000
		if watched < 0 {
			watched = 0
		}
		views = append(views, View{
			VideoID: e.VideoID, Title: e.Title, Channel: e.Channel, Thumbnail: e.Thumbnail, DurationSec: e.DurationSec,
			StartedAtMs: e.StartedAtMs, WatchedSec: int(watched), EndedBy: by,
		})
	}
	sort.SliceStable(views, func(i, j int) bool { return views[i].StartedAtMs > views[j].StartedAtMs })

	var days []Day
	for _, v := range views {
		key := time.UnixMilli(v.StartedAtMs).UTC().Add(time.Duration(tzMinutes) * time.Minute).Format("2006-01-02")
		if len(days) == 0 || days[len(days)-1].Day != key {
			days = append(days, Day{Day: key})
		}
		d := &days[len(days)-1]
		d.TotalSec += v.WatchedSec
		d.VideoCount++
	}
	if views == nil {
		views = []View{}
	}
	if days == nil {
		days = []Day{}
	}
	return Report{Entries: views, Days: days, Note: HistoryNote}
}
