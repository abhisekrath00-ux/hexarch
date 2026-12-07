package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ffmpegOrSkip(t *testing.T) string {
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		if _, e := os.Stat("/opt/instinct/media/bin/ffmpeg"); e == nil {
			os.Setenv("PATH", os.Getenv("PATH")+":/opt/instinct/media/bin")
			p = "/opt/instinct/media/bin/ffmpeg"
		} else {
			t.Skip("ffmpeg not installed")
		}
	}
	return p
}

func genMedia(t *testing.T, args ...string) []byte {
	out := filepath.Join(t.TempDir(), "m")
	a := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)
	a = append(a, out)
	if b, err := exec.Command("ffmpeg", a...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg gen: %v %s", err, b)
	}
	b, _ := os.ReadFile(out)
	return b
}

func TestVideoAudioProxies(t *testing.T) {
	ffmpegOrSkip(t)
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	vid := genMedia(t, "-f", "lavfi", "-i", "testsrc=size=1280x720:rate=15:duration=2", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "mp4")
	aud := genMedia(t, "-f", "lavfi", "-i", "sine=frequency=330:duration=2", "-c:a", "pcm_s16le", "-f", "wav")
	fv, err := a.Put(PutReq{Project: "M", Name: "clip.mp4", Body: bytes.NewReader(vid), User: "admin", Size: -1})
	if err != nil {
		t.Fatal(err)
	}
	fa, err := a.Put(PutReq{Project: "M", Name: "voice.wav", Body: bytes.NewReader(aud), User: "admin", Size: -1})
	if err != nil {
		t.Fatal(err)
	}
	// a damaged "video" must fail cleanly and not leave a proxy
	junk := make([]byte, 5000)
	rand.Read(junk)
	fj, _ := a.Put(PutReq{Project: "M", Name: "broken.mov", Body: bytes.NewReader(junk), User: "admin", Size: -1})
	for _, f := range []*FileRec{fv, fa} {
		if err := a.MakeProxy(context.Background(), f); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		m, p := a.ProxyPaths(f)
		if fileSize(m) == 0 || fileSize(p) == 0 {
			t.Fatalf("%s: proxy %d poster %d", f.Name, fileSize(m), fileSize(p))
		}
		if !a.ProxyInfoFor(f).Ready {
			t.Fatal("info not ready")
		}
	}
	// the proxy is a real, smaller 480p video
	m, _ := a.ProxyPaths(fv)
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=height,codec_name", "-of", "csv=p=0", m).Output()
	if err != nil || !strings.Contains(string(out), "h264,480") {
		t.Fatalf("probe: %v %q", err, out)
	}
	if err := a.MakeProxy(context.Background(), fj); err == nil {
		t.Fatal("broken video should fail")
	}
	if mj, _ := a.ProxyPaths(fj); fileSize(mj) != 0 {
		t.Fatal("partial proxy left behind")
	}
	for i := 0; i < 200; i++ { // let the background worker finish its own run first
		if st := a.ProxyStatusNow(); st.Queued == 0 && st.Working == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ents, _ := os.ReadDir(a.StagingDir()); func() bool {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), "work-") {
				return true
			}
		}
		return false
	}() {
		t.Fatal("temp work folder left behind")
	}
	// the original is untouched
	if readAllBytes(t, a, fv.ID) != string(vid) {
		t.Fatal("original changed")
	}
	// queue path and backfill
	os.Remove(m)
	if n := a.BackfillProxies(); n < 2 {
		t.Fatalf("backfill queued %d", n)
	}
	// missing ffmpeg is reported, not a crash
	a.DB.SetSetting("ffmpeg_path", "/nonexistent/ffmpeg")
	if err := a.MakeProxy(context.Background(), fa); err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		// fa proxy exists already so it returns nil; use a new one
		os.Remove(func() string { x, _ := a.ProxyPaths(fa); return x }())
		if err := a.MakeProxy(context.Background(), fa); err == nil {
			t.Fatal("expected ffmpeg missing error")
		}
	}
}

func readAllBytes(t *testing.T, a *App, id string) string {
	return readAll(t, a, id)
}
