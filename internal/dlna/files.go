package dlna

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxUploadBytes = 4 << 30
	shareKeepFor   = 24 * time.Hour
)

type mediaKind struct {
	mime  string
	class string
}

var kinds = map[string]mediaKind{
	".mp4":  {"video/mp4", "object.item.videoItem"},
	".m4v":  {"video/mp4", "object.item.videoItem"},
	".mov":  {"video/quicktime", "object.item.videoItem"},
	".mkv":  {"video/x-matroska", "object.item.videoItem"},
	".avi":  {"video/x-msvideo", "object.item.videoItem"},
	".webm": {"video/webm", "object.item.videoItem"},
	".3gp":  {"video/3gpp", "object.item.videoItem"},
	".mpg":  {"video/mpeg", "object.item.videoItem"},
	".mpeg": {"video/mpeg", "object.item.videoItem"},
	".wmv":  {"video/x-ms-wmv", "object.item.videoItem"},
	".jpg":  {"image/jpeg", "object.item.imageItem.photo"},
	".jpeg": {"image/jpeg", "object.item.imageItem.photo"},
	".png":  {"image/png", "object.item.imageItem.photo"},
	".gif":  {"image/gif", "object.item.imageItem.photo"},
	".bmp":  {"image/bmp", "object.item.imageItem.photo"},
	".mp3":  {"audio/mpeg", "object.item.audioItem.musicTrack"},
	".m4a":  {"audio/mp4", "object.item.audioItem.musicTrack"},
	".wav":  {"audio/wav", "object.item.audioItem.musicTrack"},
}

// Classify returns the MIME type and UPnP class for a file name, judged by its extension.
func Classify(name string) (mime, class string, ok bool) {
	k, ok := kinds[strings.ToLower(filepath.Ext(name))]
	return k.mime, k.class, ok
}

// ErrBadName is returned for names that are not a plain file name.
var ErrBadName = errors.New("invalid file name")

// CleanName accepts a plain file name only, so nothing outside the share directory can be reached.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) || len(name) > 200 {
		return "", ErrBadName
	}
	return name, nil
}

// FileServer serves the share directory (and nothing else) on the phone's LAN address.
type FileServer struct {
	Dir string

	mu    sync.Mutex
	ln    net.Listener
	token string
	ip    net.IP
}

// URLFor starts the server on ip if needed and returns the address the TV should fetch name from.
func (f *FileServer) URLFor(ip net.IP, name string) (string, error) {
	name, err := CleanName(name)
	if err != nil {
		return "", err
	}
	if _, err := f.Stat(name); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ln != nil && !f.ip.Equal(ip) {
		_ = f.ln.Close()
		f.ln = nil
	}
	if f.ln == nil {
		ln, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
		if err != nil {
			return "", fmt.Errorf("cannot start the file server on %s: %w", ip, err)
		}
		raw := make([]byte, 12)
		if _, err := rand.Read(raw); err != nil {
			_ = ln.Close()
			return "", err
		}
		f.ln, f.ip, f.token = ln, ip, hex.EncodeToString(raw)
		mux := http.NewServeMux()
		mux.HandleFunc("GET /m/{token}/{name}", f.serve)
		mux.HandleFunc("HEAD /m/{token}/{name}", f.serve)
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(ln) }()
	}
	return fmt.Sprintf("http://%s/m/%s/%s", f.ln.Addr().String(), f.token, url.PathEscape(name)), nil
}

// Close stops the server.
func (f *FileServer) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ln != nil {
		_ = f.ln.Close()
		f.ln = nil
	}
}

// Stat returns the share file called name when it is a regular file.
func (f *FileServer) Stat(name string) (os.FileInfo, error) {
	name, err := CleanName(name)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(filepath.Join(f.Dir, name))
	if err != nil {
		return nil, fmt.Errorf("file %q is not in the share folder", name)
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrBadName
	}
	return fi, nil
}

func (f *FileServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	token := f.token
	f.mu.Unlock()
	if r.PathValue("token") != token {
		http.NotFound(w, r)
		return
	}
	name, err := CleanName(r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fi, err := f.Stat(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(filepath.Join(f.Dir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	if m, _, ok := Classify(name); ok {
		w.Header().Set("Content-Type", m)
	} else if m := mime.TypeByExtension(filepath.Ext(name)); m != "" {
		w.Header().Set("Content-Type", m)
	}
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000")
	http.ServeContent(w, r, name, fi.ModTime(), file)
}

// Save stores an uploaded file under name in the share directory and removes files older than a day.
func (f *FileServer) Save(name string, body io.Reader) error {
	name, err := CleanName(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.Dir, ".upload-*")
	if err != nil {
		return err
	}
	n, err := io.Copy(tmp, io.LimitReader(body, maxUploadBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxUploadBytes {
		err = errors.New("file is too large")
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(f.Dir, name)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	f.Prune(name)
	return nil
}

// Prune deletes shared files older than a day, except keep.
func (f *FileServer) Prune(keep string) {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() == keep {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > shareKeepFor {
			_ = os.Remove(filepath.Join(f.Dir, e.Name()))
		}
	}
}
