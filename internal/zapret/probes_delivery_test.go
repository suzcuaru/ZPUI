package zapret

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeVideoNet — локальная сеть video-пробы: watch-страница, youtubei/player,
// медиа-эндпоинт и транспортный report_error. Никаких внешних вызовов.
type fakeVideoNet struct {
	srv      *httptest.Server
	mediaURL string
	// поведение фейков
	playerFormats bool
	mediaStatus   int
	mediaBody     string
	pageKey       bool
	pagePlayer    bool
	pageJSON      string
	broken        bool
}

func newFakeVideoNet(t *testing.T) *fakeVideoNet {
	t.Helper()
	f := &fakeVideoNet{playerFormats: true, mediaStatus: http.StatusPartialContent, mediaBody: "0123456789", pageKey: true}
	mux := http.NewServeMux()
	mux.HandleFunc("/watch", func(w http.ResponseWriter, r *http.Request) {
		if f.broken {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		var b strings.Builder
		b.WriteString("<html><body>")
		if f.pageKey {
			b.WriteString(`<script>ytcfg.set({"INNERTUBE_API_KEY":"test-key"});</script>`)
		}
		if f.pagePlayer {
			b.WriteString(`<script>var ytInitialPlayerResponse = ` + f.pageJSON + `;</script>`)
		}
		b.WriteString("</body></html>")
		_, _ = w.Write([]byte(b.String()))
	})
	mux.HandleFunc("/youtubei/v1/player", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "test-key" {
			http.Error(w, "bad key", http.StatusBadRequest)
			return
		}
		if !f.playerFormats {
			_, _ = w.Write([]byte(`{"streamingData":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"streamingData":{"adaptiveFormats":[{"url":"` + f.mediaURL + `","mimeType":"video/mp4"}]}}`))
	})
	mux.HandleFunc("/media", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-1023" {
			http.Error(w, "range required", http.StatusBadRequest)
			return
		}
		w.WriteHeader(f.mediaStatus)
		_, _ = w.Write([]byte(f.mediaBody))
	})
	mux.HandleFunc("/report_error", func(w http.ResponseWriter, r *http.Request) {
		if f.broken {
			http.Error(w, "gone", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.mediaURL = f.srv.URL + "/media"
	return f
}

func (f *fakeVideoNet) prober() NetProber {
	return NetProber{
		WatchBase:    f.srv.URL,
		VideoID:      "vid",
		TransportURL: f.srv.URL + "/report_error",
		HTTPClient:   f.srv.Client(),
	}
}

// R1: успех — только range-GET реального медиа-URL с 200/206 и непустым телом.
func TestVideoDeliveryProbe(t *testing.T) {
	t.Run("media delivered", func(t *testing.T) {
		f := newFakeVideoNet(t)
		res := f.prober().Video(context.Background(), 2*time.Second)
		if !res.Done || !res.OK {
			t.Fatalf("want done+ok, got %+v", res)
		}
		if res.Status != http.StatusPartialContent || res.DownBytes == 0 {
			t.Fatalf("status=%d down=%d", res.Status, res.DownBytes)
		}
	})

	t.Run("empty media body is not ok", func(t *testing.T) {
		f := newFakeVideoNet(t)
		f.mediaStatus = http.StatusOK
		f.mediaBody = ""
		res := f.prober().Video(context.Background(), 2*time.Second)
		if !res.Done || res.OK {
			t.Fatalf("empty body must be a defeat, got %+v", res)
		}
	})

	t.Run("media http error is not ok", func(t *testing.T) {
		f := newFakeVideoNet(t)
		f.mediaStatus = http.StatusForbidden
		res := f.prober().Video(context.Background(), 2*time.Second)
		if !res.Done || res.OK {
			t.Fatalf("403 must be a defeat, got %+v", res)
		}
	})

	t.Run("no media url but transport alive is degraded", func(t *testing.T) {
		f := newFakeVideoNet(t)
		f.playerFormats = false
		res := f.prober().Video(context.Background(), 2*time.Second)
		if !res.Done || res.OK {
			t.Fatalf("want degraded (done, not ok), got %+v", res)
		}
		if !strings.Contains(res.Err, "transport alive") {
			t.Fatalf("detail must say transport alive: %q", res.Err)
		}
	})

	t.Run("player response from watch page", func(t *testing.T) {
		f := newFakeVideoNet(t)
		f.pageKey = false
		f.pagePlayer = true
		f.pageJSON = `{"streamingData":{"formats":[{"url":"` + f.mediaURL + `","mimeType":"video/mp4"}]}}`
		res := f.prober().Video(context.Background(), 2*time.Second)
		if !res.Done || !res.OK {
			t.Fatalf("fallback parser must deliver media, got %+v", res)
		}
	})

	t.Run("broken parsing is unknown without transport", func(t *testing.T) {
		f := newFakeVideoNet(t)
		f.pageKey = false
		f.pagePlayer = false
		f.broken = true
		p := f.prober()
		p.TransportURL = "http://127.0.0.1:1/report_error" // закрытый порт: транспорта нет
		res := p.Video(context.Background(), 2*time.Second)
		if res.Done || res.OK {
			t.Fatalf("want unknown (no media, no transport), got %+v", res)
		}
	})
}

// balancedObject вырезает вложенный JSON-объект, не спотыкаясь о скобки в строках.
func TestBalancedObject(t *testing.T) {
	s := `x = {"a":{"b":"}"},"c":1}; y`
	i := strings.Index(s, "{")
	got, ok := balancedObject(s, i)
	if !ok || got != `{"a":{"b":"}"},"c":1}` {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	if _, ok := balancedObject("no object", 0); ok {
		t.Fatal("must fail without object")
	}
}

func TestMediaURLFromPlayerJSON(t *testing.T) {
	raw := `{"streamingData":{"adaptiveFormats":[{"url":"https://cdn/audio","mimeType":"audio/webm"},{"url":"https://cdn/video","mimeType":"video/mp4"}]}}`
	if got := mediaURLFromPlayerJSON(raw); got != "https://cdn/video" {
		t.Fatalf("video format must win: %q", got)
	}
	if got := mediaURLFromPlayerJSON(`{"streamingData":{}}`); got != "" {
		t.Fatalf("empty response: %q", got)
	}
	if got := mediaURLFromPlayerJSON("{broken"); got != "" {
		t.Fatalf("broken json: %q", got)
	}
}
