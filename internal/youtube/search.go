// Package youtube searches YouTube videos, either through the public web client
// ("innertube") API that needs no key, or through the YouTube Data API v3 when a key is set.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	innertubeURL     = "https://www.youtube.com/youtubei/v1/search?prettyPrint=false"
	innertubeVersion = "2.20241210.01.00"
	// innertubeVideosOnly is the search filter "Type: Video".
	innertubeVideosOnly = "EgIQAQ%3D%3D"
	dataAPIURL          = "https://www.googleapis.com/youtube/v3/search"
	maxResponseBytes    = 8 << 20
	defaultLimit        = 10
	maxLimit            = 25
	maxQueryLength      = 200
)

// Video is a single search result.
type Video struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Channel   string `json:"channel,omitempty"`
	Duration  string `json:"duration,omitempty"`
	Thumbnail string `json:"thumbnail"`
}

// Searcher finds YouTube videos.
type Searcher interface {
	Search(ctx context.Context, query string, limit int) ([]Video, error)
}

// Client implements Searcher.
type Client struct {
	apiKey string
	http   *http.Client
}

// NewClient creates a search client. With an empty apiKey the keyless web client API is used.
func NewClient(apiKey string) *Client {
	return &Client{apiKey: strings.TrimSpace(apiKey), http: &http.Client{Timeout: 10 * time.Second}}
}

// UsesAPIKey reports whether the official YouTube Data API is used.
func (c *Client) UsesAPIKey() bool { return c.apiKey != "" }

// ErrEmptyQuery is returned for blank search queries.
var ErrEmptyQuery = errors.New("search query is empty")

// Search returns up to limit videos matching query.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Video, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, ErrEmptyQuery
	}
	if len(query) > maxQueryLength {
		query = query[:maxQueryLength]
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if c.apiKey != "" {
		return c.searchDataAPI(ctx, query, limit)
	}
	return c.searchInnertube(ctx, query, limit)
}

func (c *Client) searchInnertube(ctx context.Context, query string, limit int) ([]Video, error) {
	payload := map[string]any{
		"context": map[string]any{
			"client": map[string]any{"clientName": "WEB", "clientVersion": innertubeVersion, "hl": "en", "gl": "US"},
		},
		"query":  query,
		"params": innertubeVideosOnly,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, innertubeURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	var data any
	if err := c.doJSON(req, &data); err != nil {
		return nil, err
	}

	var videos []Video
	walk(data, func(renderer map[string]any) bool {
		v, ok := parseVideoRenderer(renderer)
		if ok {
			videos = append(videos, v)
		}
		return len(videos) < limit
	})
	return videos, nil
}

// walk visits every "videoRenderer" object in a decoded innertube response until fn returns false.
func walk(node any, fn func(map[string]any) bool) bool {
	switch n := node.(type) {
	case map[string]any:
		if r, ok := n["videoRenderer"].(map[string]any); ok {
			return fn(r)
		}
		for _, child := range n {
			if !walk(child, fn) {
				return false
			}
		}
	case []any:
		for _, child := range n {
			if !walk(child, fn) {
				return false
			}
		}
	}
	return true
}

func parseVideoRenderer(r map[string]any) (Video, bool) {
	id, _ := r["videoId"].(string)
	title := text(r["title"])
	if id == "" || title == "" {
		return Video{}, false
	}
	return Video{
		ID:        id,
		Title:     title,
		Channel:   text(r["ownerText"]),
		Duration:  text(r["lengthText"]),
		Thumbnail: thumbnailURL(id),
	}, true
}

// text flattens innertube text objects: {"simpleText": "..."} or {"runs": [{"text": "..."}]}.
func text(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["simpleText"].(string); ok {
		return s
	}
	runs, _ := m["runs"].([]any)
	var b strings.Builder
	for _, run := range runs {
		if rm, ok := run.(map[string]any); ok {
			if s, ok := rm["text"].(string); ok {
				b.WriteString(s)
			}
		}
	}
	return b.String()
}

func (c *Client) searchDataAPI(ctx context.Context, query string, limit int) ([]Video, error) {
	q := url.Values{}
	q.Set("part", "snippet")
	q.Set("type", "video")
	q.Set("maxResults", fmt.Sprint(limit))
	q.Set("q", query)
	q.Set("key", c.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dataAPIURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Items []struct {
			ID struct {
				VideoID string `json:"videoId"`
			} `json:"id"`
			Snippet struct {
				Title        string `json:"title"`
				ChannelTitle string `json:"channelTitle"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.doJSON(req, &resp); err != nil {
		return nil, err
	}
	videos := make([]Video, 0, len(resp.Items))
	for _, it := range resp.Items {
		if it.ID.VideoID == "" {
			continue
		}
		videos = append(videos, Video{
			ID:        it.ID.VideoID,
			Title:     htmlUnescape(it.Snippet.Title),
			Channel:   htmlUnescape(it.Snippet.ChannelTitle),
			Thumbnail: thumbnailURL(it.ID.VideoID),
		})
	}
	return videos, nil
}

func (c *Client) doJSON(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("youtube search request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read youtube search response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("youtube search failed: %s", resp.Status)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode youtube search response: %w", err)
	}
	return nil
}

func thumbnailURL(id string) string {
	return "https://i.ytimg.com/vi/" + url.PathEscape(id) + "/mqdefault.jpg"
}

// htmlUnescape decodes the few entities the Data API puts into snippet titles.
var htmlUnescape = strings.NewReplacer("&amp;", "&", "&quot;", `"`, "&#39;", "'", "&lt;", "<", "&gt;", ">").Replace
