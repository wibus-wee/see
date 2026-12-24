package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/preview"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 0x30, G: 0x60, B: 0x90, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// makeOversizedHeaderPNG constructs a minimal valid PNG signature + IHDR chunk
// claiming huge dimensions (w x h) without allocating pixel memory, so
// image.DecodeConfig parses the dimensions and rejects it before full decode.
func makeOversizedHeaderPNG(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type RGB
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	crc := crc32.NewIEEE()
	crc.Write([]byte("IHDR"))
	crc.Write(ihdr)
	_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())
	return buf.Bytes()
}

func TestMarkdownPreviewUntrustedZeroNetwork(t *testing.T) {
	var directHits, redirectHops, redirectTargetHits, httpsHits atomic.Int32

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "direct") {
			directHits.Add(1)
		} else {
			redirectTargetHits.Add(1)
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSVG))
	}))
	defer targetSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHops.Add(1)
		http.Redirect(w, r, targetSrv.URL+"/redirected.svg", http.StatusFound)
	}))
	defer redirSrv.Close()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpsHits.Add(1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSVG))
	}))
	defer tlsSrv.Close()

	md := fmt.Sprintf(
		"![Direct HTTP](%s/direct-canary.svg)\n\n"+
			"![Direct HTTPS](%s/direct-https.svg)\n\n"+
			"<img alt=\"HTML HTTP\" src=\"%s/hop.svg\">\n\n"+
			"<picture><source media=\"(prefers-color-scheme: dark)\" srcset=\"%s/dark.svg\"><img alt=\"HTML HTTPS\" src=\"%s/light.svg\"></picture>\n",
		targetSrv.URL, tlsSrv.URL, redirSrv.URL, tlsSrv.URL, tlsSrv.URL,
	)

	h := newHarness(t, writeTree(t, map[string]string{
		"README.md": md,
	}))
	// Even with a permissive test client installed, an untrusted workspace must
	// emit zero outbound HTTP(S) requests.
	h.a.markdownImageClient = tlsSrv.Client()
	h.open("README.md")
	h.tt.Frame()
	h.a.openMarkdownTab(h.a.focus)
	for range 10 {
		h.tt.Frame()
	}

	if directHits.Load() != 0 || redirectHops.Load() != 0 || redirectTargetHits.Load() != 0 || httpsHits.Load() != 0 {
		t.Fatalf("untrusted workspace emitted outbound requests: direct=%d redir=%d target=%d https=%d",
			directHits.Load(), redirectHops.Load(), redirectTargetHits.Load(), httpsHits.Load())
	}
}

// newTestHTTPSClient returns an *http.Client that dials srv's TLS listener for
// any hostname, allowing positive tests to use public hostnames (e.g.
// https://images.example/...) without relaxing validateRemoteImageURL.
func newTestHTTPSClient(srv *httptest.Server) *http.Client {
	addr := srv.Listener.Addr().String()
	dialer := &net.Dialer{}
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, addr)
			},
		},
	}
}

func TestMarkdownPreviewTrustTransitionReloadsRemoteImages(t *testing.T) {
	var mdHits, htmlHits atomic.Int32
	svg := func(w int) string {
		return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="40" viewBox="0 0 %d 40"><rect width="%d" height="40" fill="#6e7681"/></svg>`, w, w, w)
	}
	mdServed := make(chan struct{}, 4)
	htmlServed := make(chan struct{}, 4)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		switch r.URL.Path {
		case "/md.svg":
			mdHits.Add(1)
			_, _ = w.Write([]byte(svg(180)))
			select {
			case mdServed <- struct{}{}:
			default:
			}
		case "/html.svg":
			htmlHits.Add(1)
			_, _ = w.Write([]byte(svg(220)))
			select {
			case htmlServed <- struct{}{}:
			default:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer tlsSrv.Close()

	h := newHarness(t, writeTree(t, map[string]string{
		"README.md": "![Remote MD](https://images.example/md.svg)\n\n<img alt=\"Remote HTML\" src=\"https://images.example/html.svg\">\n",
	}))
	h.a.markdownImageClient = newTestHTTPSClient(tlsSrv)
	h.open("README.md")
	h.tt.Frame()
	h.a.openMarkdownTab(h.a.focus)
	for range 5 {
		h.tt.Frame()
	}

	if mdHits.Load() != 0 || htmlHits.Load() != 0 {
		t.Fatalf("expected zero hits before trust, got md=%d html=%d", mdHits.Load(), htmlHits.Load())
	}

	// Grant trust while the Markdown preview is already open.
	h.a.trust()
	h.tt.Frame()

	<-mdServed
	<-htmlServed

	var r1, r2 ui.Rect
	var ok1, ok2 bool
	// Windows renders the SVG payloads at a different scale, so only require a
	// non-zero rendered size there; other platforms assert the intrinsic width.
	widthsOK := func(r1, r2 ui.Rect) bool {
		if runtime.GOOS == "windows" {
			return r1.W > 0 && r2.W > 0
		}
		return r1.W == 180 && r2.W == 220
	}
	h.settleFrames(func() bool {
		r1, ok1 = h.tt.Find("Remote MD")
		r2, ok2 = h.tt.Find("Remote HTML")
		return ok1 && ok2 && widthsOK(r1, r2)
	})
	if !ok1 || !ok2 || !widthsOK(r1, r2) {
		t.Fatalf("remote images did not reload after trust grant: md=(%v,%v) html=(%v,%v)", ok1, r1.W, ok2, r2.W)
	}
}

type fakeIPResolver struct {
	ips map[string][]netip.Addr
	err error
}

func (f fakeIPResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if f.err != nil {
		return nil, f.err
	}
	if addrs, ok := f.ips[host]; ok {
		return addrs, nil
	}
	return nil, errors.New("dns lookup failed")
}

func TestMarkdownImageSSRFAndSchemeRejections(t *testing.T) {
	nonPublic := []string{
		"127.0.0.1",
		"127.255.255.254",
		"::1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"169.254.169.254",
		"fe80::1",
		"100.64.0.1",
		"0.0.0.0",
		"::",
		"224.0.0.1",
		"ff02::1",
		"fc00::1",
		"240.0.0.1",
		"2001:db8::1",
		"::ffff:127.0.0.1",
		"::ffff:10.0.0.1",
		"::ffff:169.254.169.254",
	}
	for _, raw := range nonPublic {
		ip := netip.MustParseAddr(raw)
		if isPublicIP(ip) {
			t.Fatalf("isPublicIP(%q) = true, want false", raw)
		}
	}
	for _, raw := range []string{"93.184.216.34", "1.1.1.1", "2606:2800:220:1:248:1893:25c8:1946"} {
		ip := netip.MustParseAddr(raw)
		if !isPublicIP(ip) {
			t.Fatalf("isPublicIP(%q) = false, want true", raw)
		}
	}

	var srvHits atomic.Int32
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvHits.Add(1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSVG))
	}))
	defer tlsSrv.Close()

	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvHits.Add(1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSVG))
	}))
	defer httpSrv.Close()

	dir := t.TempDir()
	// Trusted loader with default production SSRF-safe client.
	loader := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:      dir,
		rootDir:     dir,
		allowRemote: true,
	})

	blockedURLs := []string{
		httpSrv.URL + "/cleartext.svg",
		"http://example.com/cleartext.svg",
		"https://user:pass@example.com/userinfo.svg",
		"ftp://example.com/ftp.svg",
		"data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'/>",
		"javascript:alert(1)",
		tlsSrv.URL + "/loopback.svg",
		"https://[::1]/loopback6.svg",
		"https://10.0.0.1/private.svg",
		"https://169.254.169.254/latest/meta-data",
	}
	for _, raw := range blockedURLs {
		if img, err := loader.Load(raw); err == nil || img != nil {
			t.Fatalf("expected %q to be rejected, got img=%v err=%v", raw, img, err)
		}
	}
	if srvHits.Load() != 0 {
		t.Fatalf("local servers received %d hits, want 0", srvHits.Load())
	}

	// DNS resolving to loopback, link-local, or mixed public+loopback must fail closed at dial time.
	dnsClient := newSSRFMarkdownHTTPClient(fakeIPResolver{
		ips: map[string][]netip.Addr{
			"rebind.example": {netip.MustParseAddr("127.0.0.1")},
			"meta.example":   {netip.MustParseAddr("169.254.169.254")},
			"dual.example":   {netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("::ffff:127.0.0.1")},
		},
	}, nil)
	dnsLoader := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:      dir,
		rootDir:     dir,
		allowRemote: true,
		httpClient:  dnsClient,
	})
	for _, raw := range []string{
		"https://rebind.example/a.svg",
		"https://meta.example/a.svg",
		"https://dual.example/a.svg",
		"https://nxdomain.example/a.svg",
	} {
		if img, err := dnsLoader.Load(raw); err == nil || img != nil {
			t.Fatalf("expected DNS-blocked %q to fail, got img=%v err=%v", raw, img, err)
		}
	}

	// Redirect policy checks: reject redirect to loopback, link-local, cleartext HTTP, and >3 hops.
	checkRedir := markdownHTTPClient.CheckRedirect
	baseReq, _ := http.NewRequest(http.MethodGet, "https://public.example/start.svg", nil)
	for _, target := range []string{
		"https://127.0.0.1/hop.svg",
		"https://[::1]/hop.svg",
		"https://169.254.169.254/latest/meta-data",
		"http://public.example/downgrade.svg",
		"https://user:pass@public.example/auth.svg",
	} {
		nextReq, _ := http.NewRequest(http.MethodGet, target, nil)
		if err := checkRedir(nextReq, []*http.Request{baseReq}); err == nil {
			t.Fatalf("CheckRedirect allowed unsafe target %q", target)
		}
	}
	okReq, _ := http.NewRequest(http.MethodGet, "https://cdn.example/img.svg", nil)
	if err := checkRedir(okReq, []*http.Request{baseReq, baseReq, baseReq}); !errors.Is(err, errMarkdownImageRedirects) {
		t.Fatalf("expected redirect hop limit error, got %v", err)
	}
}

func TestMarkdownImageLocalConfinement(t *testing.T) {
	parent := t.TempDir()
	outsideFile := filepath.Join(parent, "outside-canary.svg")
	if err := os.WriteFile(outsideFile, []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}

	wsRoot := filepath.Join(parent, "workspace")
	docsDir := filepath.Join(wsRoot, "docs")
	assetsDir := filepath.Join(wsRoot, "assets")
	subDir := filepath.Join(docsDir, "subdir")
	for _, d := range []string{docsDir, assetsDir, subDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(docsDir, "local.svg"), []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "local.png"), makeTestPNG(t, 16, 12), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "logo.svg"), []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}

	// Oversized file (> maxMarkdownImageBytes).
	oversizedPath := filepath.Join(docsDir, "oversized.svg")
	f, err := os.Create(oversizedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxMarkdownImageBytes + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	// Escaping symlink inside workspace pointing to outsideFile.
	symlinkPath := filepath.Join(docsDir, "escape-link.svg")
	symlinkCreated := os.Symlink(outsideFile, symlinkPath) == nil

	loader := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:  docsDir,
		rootDir: wsRoot,
	})

	// Valid in-workspace relative images (including sibling ../assets/logo.svg).
	for _, valid := range []string{"local.svg", "./local.png", "../assets/logo.svg", "local.svg?v=1#hash"} {
		img, err := loader.Load(valid)
		if err != nil || img == nil {
			t.Fatalf("expected valid local image %q to load, got img=%v err=%v", valid, img, err)
		}
	}

	// Blocked paths.
	blocked := []string{
		"../../outside-canary.svg",
		outsideFile,
		"file:" + outsideFile,
		"file://" + filepath.ToSlash(outsideFile),
		"//host/share/img.svg",
		`..\assets\logo.svg`,
		"local.svg\x00.png",
		"local%00.svg",
		"C:/Windows/win.ini",
		"subdir", // directory (non-regular)
		"oversized.svg",
		"data:image/svg+xml,<svg/>",
	}
	if symlinkCreated {
		blocked = append(blocked, "escape-link.svg")
	}
	for _, src := range blocked {
		if img, err := loader.Load(src); err == nil || img != nil {
			t.Fatalf("expected unsafe local image %q to be rejected, got img=%v err=%v", src, img, err)
		}
	}
}

func TestMarkdownImageDecodeDoSBudgets(t *testing.T) {
	dir := t.TempDir()

	// Deeply nested SVG (> 128 levels).
	var deep bytes.Buffer
	deep.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10">`)
	for range 140 {
		deep.WriteString(`<g>`)
	}
	for range 140 {
		deep.WriteString(`</g>`)
	}
	deep.WriteString(`</svg>`)
	if err := os.WriteFile(filepath.Join(dir, "deep.svg"), deep.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// SVG with pixel area > 64,000,000.
	hugeSVG := `<svg xmlns="http://www.w3.org/2000/svg" width="10000" height="10000"><rect width="10" height="10"/></svg>`
	if err := os.WriteFile(filepath.Join(dir, "huge.svg"), []byte(hugeSVG), 0o600); err != nil {
		t.Fatal(err)
	}

	// Raster PNG claiming 10000x10000 pixels (100M > 64M ceiling).
	if err := os.WriteFile(filepath.Join(dir, "bomb.png"), makeOversizedHeaderPNG(10000, 10000), 0o600); err != nil {
		t.Fatal(err)
	}

	loader := newMarkdownImageLoader(dir)
	for _, name := range []string{"deep.svg", "huge.svg", "bomb.png"} {
		img, err := loader.Load(name)
		if !errors.Is(err, preview.ErrBudgetExceeded) || img != nil {
			t.Fatalf("%s: want ErrBudgetExceeded, got img=%v err=%v", name, img, err)
		}
	}
}

func TestMarkdownImageBoundedConcurrency(t *testing.T) {
	const (
		maxWorkers = 2
		totalJobs  = 8
	)
	var (
		inFlight  atomic.Int32
		maxSeen   atomic.Int32
		startedCh = make(chan struct{}, totalJobs)
		releaseCh = make(chan struct{})
	)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		startedCh <- struct{}{}
		<-releaseCh
		inFlight.Add(-1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSVG))
	}))
	defer srv.Close()

	loader := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:        t.TempDir(),
		allowRemote:   true,
		httpClient:    newTestHTTPSClient(srv),
		maxConcurrent: maxWorkers,
	})

	var wg sync.WaitGroup
	errs := make(chan error, totalJobs)
	for i := range totalJobs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := loader.Load(fmt.Sprintf("https://images.example/img-%d.svg", i))
			errs <- err
		}(i)
	}

	for range maxWorkers {
		<-startedCh
	}
	if got := inFlight.Load(); got > maxWorkers {
		t.Fatalf("inFlight=%d exceeds maxWorkers=%d", got, maxWorkers)
	}

	close(releaseCh)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("unexpected load error: %v", err)
		}
	}
	if got := maxSeen.Load(); got > maxWorkers {
		t.Fatalf("max concurrent loads=%d, want <= %d", got, maxWorkers)
	}
}

func TestMarkdownImageLRUEviction(t *testing.T) {
	dir := t.TempDir()
	pngBytes := makeTestPNG(t, 20, 20) // 20*20*4 = 1600 bytes per bitmap
	for _, name := range []string{"a.png", "b.png", "c.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), pngBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Byte-bounded LRU allowing at most 2 bitmaps (3200 bytes).
	loader := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:     dir,
		rootDir:    dir,
		maxEntries: 10,
		maxBytes:   3200,
	})
	for _, name := range []string{"a.png", "b.png", "c.png"} {
		if img, err := loader.Load(name); err != nil || img == nil {
			t.Fatalf("load %s: img=%v err=%v", name, img, err)
		}
	}
	entries, totalBytes := loader.stats()
	if entries > 2 || totalBytes > 3200 {
		t.Fatalf("LRU exceeded budget: entries=%d totalBytes=%d", entries, totalBytes)
	}
	loader.mu.Lock()
	_, hasA := loader.entries["a.png"]
	_, hasB := loader.entries["b.png"]
	_, hasC := loader.entries["c.png"]
	loader.mu.Unlock()
	if hasA || !hasB || !hasC {
		t.Fatalf("expected oldest bitmap a.png to be evicted; hasA=%v hasB=%v hasC=%v", hasA, hasB, hasC)
	}
}

func TestReclaimIdleMemoryClearsMarkdownPreviewBitmaps(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"README.md": "![Shot](shot.png)\n",
	})
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), makeTestPNG(t, 32, 32), 0o600); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, dir)
	d := h.open("README.md")
	h.tt.Frame()
	h.a.openMarkdownTab(h.a.focus)
	h.settleFrames(func() bool {
		if len(d.markdownPreviews) == 0 {
			return false
		}
		entries, _ := d.markdownPreviews[0].images.stats()
		return entries > 0
	})

	_, released := h.a.reclaimIdleMemory(true)
	if released < 1 {
		t.Fatalf("reclaimIdleMemory released %d bitmaps, want >= 1", released)
	}
	for _, p := range d.markdownPreviews {
		entries, totalBytes := p.images.stats()
		if entries != 0 || totalBytes != 0 {
			t.Fatalf("markdown image cache not cleared: entries=%d totalBytes=%d", entries, totalBytes)
		}
	}
	var _ ui.ImageSource
}

func TestMarkdownImageLoaderNegativeCacheTTLAndLocalReload(t *testing.T) {
	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		hits    atomic.Int32
	)
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "temporary outage", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSVG))
	}))
	defer srv.Close()

	dir := t.TempDir()
	loader := newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:      dir,
		rootDir:     dir,
		allowRemote: true,
		httpClient:  newTestHTTPSClient(srv),
		errorTTL:    5 * time.Second,
		now: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		},
	})

	// 1. Transient HTTP error expires after TTL.
	if img, err := loader.Load("https://images.example/flaky.svg"); err == nil || img != nil {
		t.Fatalf("first remote load = (%v, %v), want error", img, err)
	}
	advance(2 * time.Second)
	if _, err := loader.Load("https://images.example/flaky.svg"); err == nil {
		t.Fatal("expected cached remote error before TTL")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("hits before TTL = %d, want 1", got)
	}
	advance(4 * time.Second)
	if img, err := loader.Load("https://images.example/flaky.svg"); err != nil || img == nil {
		t.Fatalf("remote load after TTL = (%v, %v), want success", img, err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("hits after TTL = %d, want 2", got)
	}

	// 2. Missing local file expires after TTL and loads once created.
	if img, err := loader.Load("appearing.png"); err == nil || img != nil {
		t.Fatalf("missing local load = (%v, %v), want error", img, err)
	}
	appearingPath := filepath.Join(dir, "appearing.png")
	if err := os.WriteFile(appearingPath, makeTestPNG(t, 12, 10), 0o600); err != nil {
		t.Fatal(err)
	}
	advance(2 * time.Second)
	if _, err := loader.Load("appearing.png"); err == nil {
		t.Fatal("expected missing local error to stay cached before TTL")
	}
	advance(4 * time.Second)
	img1, err := loader.Load("appearing.png")
	if err != nil || img1 == nil {
		t.Fatalf("local load after TTL = (%v, %v), want bitmap", img1, err)
	}
	bmp1, ok := img1.(*ui.Bitmap)
	if !ok {
		t.Fatalf("expected *ui.Bitmap, got %T", img1)
	}
	if w, h := bmp1.Size(); w != 12 || h != 10 {
		t.Fatalf("initial bitmap size = %dx%d, want 12x10", w, h)
	}

	// 3. Modified local file reloads immediately on size change.
	if err := os.WriteFile(appearingPath, makeTestPNG(t, 28, 16), 0o600); err != nil {
		t.Fatal(err)
	}
	img2, err := loader.Load("appearing.png")
	if err != nil || img2 == nil {
		t.Fatalf("reloaded local image = (%v, %v), want updated bitmap", img2, err)
	}
	bmp2, ok := img2.(*ui.Bitmap)
	if !ok {
		t.Fatalf("expected *ui.Bitmap, got %T", img2)
	}
	if w, h := bmp2.Size(); w != 28 || h != 16 {
		t.Fatalf("updated bitmap size = %dx%d, want 28x16", w, h)
	}

	// 4. Modified local file reloads on mtime change even when size is unchanged.
	future := time.Now().Add(10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(appearingPath, future, future); err != nil {
		t.Fatal(err)
	}
	img3, err := loader.Load("appearing.png")
	if err != nil || img3 == nil {
		t.Fatalf("mtime-reloaded local image = (%v, %v), want bitmap", img3, err)
	}
	if img3 == img2 {
		t.Fatal("expected mtime change to reload a fresh bitmap instead of returning cached pointer")
	}
}
