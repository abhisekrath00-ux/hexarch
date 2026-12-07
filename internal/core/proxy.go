package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Proxy generation: small preview copies of video and audio files made with
// ffmpeg. Proxies live under DataDir/proxies and are never part of the archive
// copies. They can always be rebuilt from the original, so they are not backed up.
// Encrypted files get no proxy (a proxy would be a readable copy of the content).

type proxyState struct {
	once   sync.Once
	q      chan string
	mu     sync.Mutex
	queued map[string]bool
	done   atomic.Int64
	failed atomic.Int64
	busy   atomic.Int64
	last   atomic.Value // string
}

func (a *App) pxInit() {
	a.px.once.Do(func() {
		a.px.q = make(chan string, 4096)
		a.px.queued = map[string]bool{}
	})
}

// ProxyKind says what a file would get: "video", "audio", "image" or "".
func ProxyKind(docType string) string {
	switch docType {
	case "Video":
		return "video"
	case "Audio":
		return "audio"
	case "Image":
		return "image"
	}
	return ""
}

// FFmpegPath returns the ffmpeg binary: the setting, then PATH.
func (a *App) FFmpegPath() string {
	if p := a.DB.Setting("ffmpeg_path"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return ""
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

func (a *App) proxyDir() string { return filepath.Join(a.Cfg.DataDir, "proxies") }

// ProxyPaths returns where the proxy and poster of a file are kept.
func (a *App) ProxyPaths(f *FileRec) (media, poster string) {
	d := a.proxyDir()
	switch ProxyKind(f.DocType) {
	case "video":
		return filepath.Join(d, f.ID+".mp4"), filepath.Join(d, f.ID+".poster.jpg")
	case "audio":
		return filepath.Join(d, f.ID+".m4a"), filepath.Join(d, f.ID+".wave.png")
	}
	return "", ""
}

// proxyLimit is the largest file that gets a preview (bytes, 0 = no limit).
func (a *App) proxyLimit() int64 { return int64(a.DB.SettingInt("proxy_max_gb")) << 30 }

// QueueProxy schedules proxy generation for video and audio (images are made on demand).
func (a *App) QueueProxy(f *FileRec) {
	if f == nil || f.Enc {
		return
	}
	if lim := a.proxyLimit(); lim > 0 && f.Size > lim {
		return
	}
	k := ProxyKind(f.DocType)
	if (k == "video" && !a.DB.SettingBool("proxy_video")) || (k == "audio" && !a.DB.SettingBool("proxy_audio")) || (k != "video" && k != "audio") {
		return
	}
	a.pxInit()
	a.px.mu.Lock()
	if a.px.queued[f.ID] {
		a.px.mu.Unlock()
		return
	}
	a.px.queued[f.ID] = true
	a.px.mu.Unlock()
	select {
	case a.px.q <- f.ID:
	default:
		a.px.mu.Lock()
		delete(a.px.queued, f.ID)
		a.px.mu.Unlock()
	}
}

func (a *App) proxyLoop(ctx context.Context) {
	a.pxInit()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-a.px.q:
			a.px.busy.Add(1)
			f, err := a.GetFile(id)
			if err == nil {
				err = a.MakeProxy(ctx, f)
			}
			a.px.busy.Add(-1)
			a.px.mu.Lock()
			delete(a.px.queued, id)
			a.px.mu.Unlock()
			if err != nil && !errors.Is(err, context.Canceled) {
				a.px.failed.Add(1)
				a.px.last.Store(fmt.Sprintf("%s: %v", id, err))
				a.Log.Printf("proxy %s: %v", id, err)
			} else if err == nil {
				a.px.done.Add(1)
			}
		}
	}
}

// MakeProxy builds the proxy and poster now. It works from a temporary copy so
// ffmpeg can seek (MP4 files often keep their index at the end).
func (a *App) MakeProxy(ctx context.Context, f *FileRec) error {
	if f.Enc {
		return errors.New("encrypted files get no proxy")
	}
	kind := ProxyKind(f.DocType)
	if kind != "video" && kind != "audio" {
		return errors.New("no proxy for this file type")
	}
	ff := a.FFmpegPath()
	if ff == "" {
		return errors.New("ffmpeg is not installed")
	}
	if lim := a.proxyLimit(); lim > 0 && f.Size > lim {
		return fmt.Errorf("file is larger than the preview limit (%s, setting proxy_max_gb); the original is streamed instead", HumanBytes(lim))
	}
	media, poster := a.ProxyPaths(f)
	if st, err := os.Stat(media); err == nil && st.Size() > 0 {
		return nil
	}
	os.MkdirAll(a.proxyDir(), 0o755)
	work := a.StagingDir()
	if FreeIn(work) < f.Size+StagingReserve {
		work = a.proxyDir()
	}
	if FreeIn(work) < f.Size+StagingReserve {
		return errors.New("not enough free space to build a preview")
	}
	tmpDir, err := os.MkdirTemp(work, "work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	src := filepath.Join(tmpDir, "src"+strings.ToLower(filepath.Ext(f.Name)))
	h, err := a.OpenFile(f.ID)
	if err != nil {
		return err
	}
	out, err := os.Create(src)
	if err != nil {
		h.Close()
		return err
	}
	_, err = io.Copy(out, h)
	h.Close()
	out.Close()
	if err != nil {
		return err
	}
	height := a.DB.SettingInt("proxy_height")
	if height < 120 || height > 2160 {
		height = 480
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Hour)
	defer cancel()
	run := func(args ...string) error {
		cmd := exec.CommandContext(cctx, ff, append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}, args...)...)
		var eb bytes.Buffer
		cmd.Stderr = &eb
		if err := cmd.Run(); err != nil {
			m := strings.TrimSpace(eb.String())
			if len(m) > 300 {
				m = m[len(m)-300:]
			}
			return fmt.Errorf("ffmpeg: %v: %s", err, m)
		}
		return nil
	}
	tmpM := filepath.Join(tmpDir, "out"+filepath.Ext(media))
	tmpP := filepath.Join(tmpDir, "out"+filepath.Ext(poster))
	if kind == "video" {
		if err := run("-i", src, "-map", "0:v:0", "-map", "0:a:0?", "-vf", "scale=-2:'min("+strconv.Itoa(height)+",ih)'",
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "28", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", tmpM); err != nil {
			return err
		}
		// poster: one frame from 10% in, falling back to the first frame
		if err := run("-ss", "1", "-i", src, "-frames:v", "1", "-vf", "scale=320:-2", tmpP); err != nil || fileSize(tmpP) == 0 {
			if err := run("-i", src, "-frames:v", "1", "-vf", "scale=320:-2", tmpP); err != nil {
				return err
			}
		}
	} else {
		if err := run("-i", src, "-vn", "-map", "0:a:0", "-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", tmpM); err != nil {
			return err
		}
		if err := run("-i", src, "-filter_complex", "showwavespic=s=640x120:colors=#4f8cff", "-frames:v", "1", tmpP); err != nil {
			a.Log.Printf("waveform %s: %v", f.ID, err) // the audio proxy is still useful
		}
	}
	if fileSize(tmpP) > 0 {
		if err := os.Rename(tmpP, poster); err != nil {
			return err
		}
	}
	return os.Rename(tmpM, media) // the proxy appears only when complete
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// ProxyInfo says whether a proxy exists for a file.
type ProxyInfo struct {
	Kind      string `json:"kind"`
	Ready     bool   `json:"ready"`
	Queued    bool   `json:"queued"`
	Size      int64  `json:"size"`
	HasPoster bool   `json:"has_poster"`
	Reason    string `json:"reason,omitempty"`
}

func (a *App) ProxyInfoFor(f *FileRec) ProxyInfo {
	k := ProxyKind(f.DocType)
	pi := ProxyInfo{Kind: k}
	switch {
	case k == "":
		pi.Reason = "no proxy for this file type"
	case f.Enc:
		pi.Reason = "encrypted files get no proxy"
	case k == "image":
		pi.Ready = true
	default:
		media, poster := a.ProxyPaths(f)
		pi.Size = fileSize(media)
		pi.Ready = pi.Size > 0
		pi.HasPoster = fileSize(poster) > 0
		a.pxInit()
		a.px.mu.Lock()
		pi.Queued = a.px.queued[f.ID]
		a.px.mu.Unlock()
		if !pi.Ready && a.FFmpegPath() == "" {
			pi.Reason = "ffmpeg is not installed on this server"
		} else if lim := a.proxyLimit(); !pi.Ready && lim > 0 && f.Size > lim {
			pi.Reason = "file is larger than the preview limit (" + HumanBytes(lim) + "); the original is streamed instead"
		}
	}
	return pi
}

// ProxyStatus is the overview shown on the Integrations page.
type ProxyStatus struct {
	FFmpeg   string `json:"ffmpeg"`
	Video    bool   `json:"video_enabled"`
	Audio    bool   `json:"audio_enabled"`
	Height   int    `json:"height"`
	Queued   int    `json:"queued"`
	Working  int64  `json:"working"`
	Done     int64  `json:"done"`
	Failed   int64  `json:"failed"`
	LastFail string `json:"last_error,omitempty"`
	Missing  int    `json:"missing"`
}

func (a *App) ProxyStatusNow() ProxyStatus {
	a.pxInit()
	s := ProxyStatus{FFmpeg: a.FFmpegPath(), Video: a.DB.SettingBool("proxy_video"), Audio: a.DB.SettingBool("proxy_audio"), Height: a.DB.SettingInt("proxy_height"),
		Working: a.px.busy.Load(), Done: a.px.done.Load(), Failed: a.px.failed.Load()}
	a.px.mu.Lock()
	s.Queued = len(a.px.queued)
	a.px.mu.Unlock()
	if v, ok := a.px.last.Load().(string); ok {
		s.LastFail = v
	}
	for _, f := range a.proxyCandidates() {
		if m, _ := a.ProxyPaths(f); fileSize(m) == 0 {
			s.Missing++
		}
	}
	return s
}

func (a *App) proxyCandidates() []*FileRec {
	rows, err := a.DB.Query(`SELECT id FROM files WHERE doctype IN ('Video','Audio') AND enc=0 AND deleted=0 AND is_current=1`)
	if err != nil {
		return nil
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	var out []*FileRec
	for _, id := range ids {
		if f, err := a.GetFile(id); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// BackfillProxies queues every video and audio file that has no proxy yet.
func (a *App) BackfillProxies() int {
	n := 0
	for _, f := range a.proxyCandidates() {
		if m, _ := a.ProxyPaths(f); fileSize(m) == 0 {
			a.QueueProxy(f)
			n++
		}
	}
	return n
}

// RemoveProxy deletes the proxy files of a file (used when a file is purged).
func (a *App) RemoveProxy(f *FileRec) {
	m, p := a.ProxyPaths(f)
	if m != "" {
		os.Remove(m)
		os.Remove(p)
	}
}
