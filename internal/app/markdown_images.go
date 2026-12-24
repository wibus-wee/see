package app

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/preview"
	"see/internal/workspace"
)

const (
	maxMarkdownImageBytes              = 20 << 20 // 20 MiB
	maxMarkdownImageRedirects          = 3
	defaultMaxConcurrentMarkdownImages = 4
	defaultMarkdownImageCacheMaxEntry  = 64
	defaultMarkdownImageCacheMaxBytes  = 64 << 20 // 64 MiB
	markdownImageErrorOverheadBytes    = 256
	defaultMarkdownImageErrorTTL       = 5 * time.Second
)

var (
	errRemoteMarkdownImagesBlocked = errors.New("remote markdown images are blocked in untrusted workspaces")
	errMarkdownImageNonPublicIP    = errors.New("remote markdown image target resolves to a non-public IP address")
	errMarkdownImageScheme         = errors.New("remote markdown image requires https")
	errMarkdownImageUserinfo       = errors.New("remote markdown image URL must not contain userinfo")
	errMarkdownImageRedirects      = errors.New("remote markdown image exceeded redirect limit")
	errMarkdownImageUnsafePath     = errors.New("local markdown image path is not allowed")
	errMarkdownImageNotRegular     = errors.New("local markdown image must be a regular file")
)

var nonPublicIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network" (RFC 1122)
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT / shared address space (RFC 6598)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking (RFC 2544)
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved / broadcast
	netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use prefix
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001:2::/48"),     // benchmarking
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
}

// isPublicIP reports whether ip is a globally routable public IP address.
// IPv4-mapped IPv6 addresses are unmapped before evaluation so ::ffff:127.0.0.1
// and similar forms are rejected identically to their IPv4 equivalents.
func isPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return false
	}
	if ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsUnspecified() {
		return false
	}
	for _, prefix := range nonPublicIPPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func validateRemoteImageURL(u *url.URL) error {
	if u == nil {
		return errMarkdownImageScheme
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("%w: %q", errMarkdownImageScheme, u.Scheme)
	}
	if u.User != nil {
		return errMarkdownImageUserinfo
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("remote markdown image URL missing host")
	}
	if ip, err := netip.ParseAddr(host); err == nil && !isPublicIP(ip) {
		return fmt.Errorf("%w: %s", errMarkdownImageNonPublicIP, ip)
	}
	return nil
}

type ipResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

func newSSRFMarkdownTransport(resolver ipResolver, dialer *net.Dialer) *http.Transport {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	if dialer == nil {
		dialer = &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}
	}
	return &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || host == "" || port == "" {
				return nil, fmt.Errorf("invalid remote markdown image address %q", addr)
			}
			if ip, err := netip.ParseAddr(host); err == nil {
				if !isPublicIP(ip) {
					return nil, fmt.Errorf("%w: %s", errMarkdownImageNonPublicIP, ip)
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			}
			ips, err := resolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, fmt.Errorf("resolve remote markdown image host %q: %w", host, err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("resolve remote markdown image host %q: no addresses", host)
			}
			// Fail closed if any resolved address is non-public, and dial the
			// validated IP literal directly to prevent DNS rebinding.
			for _, ip := range ips {
				if !isPublicIP(ip) {
					return nil, fmt.Errorf("%w: %s (%s)", errMarkdownImageNonPublicIP, host, ip)
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

func newSSRFMarkdownHTTPClient(resolver ipResolver, dialer *net.Dialer) *http.Client {
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: newSSRFMarkdownTransport(resolver, dialer),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxMarkdownImageRedirects {
				return errMarkdownImageRedirects
			}
			if err := validateRemoteImageURL(req.URL); err != nil {
				return err
			}
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			req.Header.Del("Proxy-Authorization")
			return nil
		},
	}
}

var markdownHTTPClient = newSSRFMarkdownHTTPClient(nil, nil)

// markdownImageLoader loads the images of Markdown previews: regular files
// confined to the document's workspace root (or document directory when outside
// a workspace), or trust-gated public HTTPS images, bounded in size, decode
// budgets, concurrency, and LRU memory.
type markdownImageLoader struct {
	httpClient *http.Client
	sem        chan struct{}
	maxEntries int
	maxBytes   int64
	errorTTL   time.Duration
	now        func() time.Time

	mu          sync.Mutex
	docDir      string
	rootDir     string
	allowRemote bool
	gen         uint64
	inflight    map[string]*markdownImageLoad
	entries     map[string]*list.Element
	lru         *list.List
	totalBytes  int64
}

type markdownImageLoad struct {
	done chan struct{}
	src  ui.ImageSource
	err  error
}

type localImageMeta struct {
	path    string
	modTime time.Time
	size    int64
}

type markdownImageCacheEntry struct {
	key           string
	src           ui.ImageSource
	err           error
	bytes         int64
	isRemote      bool
	blockedRemote bool
	localPath     string
	modTime       time.Time
	fileSize      int64
	expiresAt     time.Time
}

type markdownImageLoaderConfig struct {
	docDir        string
	rootDir       string
	allowRemote   bool
	httpClient    *http.Client
	maxConcurrent int
	maxEntries    int
	maxBytes      int64
	errorTTL      time.Duration
	now           func() time.Time
}

func newMarkdownImageLoader(dir string) *markdownImageLoader {
	return newMarkdownImageLoaderWithConfig(markdownImageLoaderConfig{
		docDir:  dir,
		rootDir: dir,
	})
}

func newMarkdownImageLoaderWithConfig(cfg markdownImageLoaderConfig) *markdownImageLoader {
	docDir := filepath.Clean(cfg.docDir)
	rootDir := cfg.rootDir
	if rootDir == "" {
		rootDir = docDir
	} else {
		rootDir = filepath.Clean(rootDir)
	}
	client := cfg.httpClient
	if client == nil {
		client = markdownHTTPClient
	}
	maxConcurrent := cfg.maxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = defaultMaxConcurrentMarkdownImages
	}
	maxEntries := cfg.maxEntries
	if maxEntries <= 0 {
		maxEntries = defaultMarkdownImageCacheMaxEntry
	}
	maxBytes := cfg.maxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMarkdownImageCacheMaxBytes
	}
	errorTTL := cfg.errorTTL
	if errorTTL <= 0 {
		errorTTL = defaultMarkdownImageErrorTTL
	}
	return &markdownImageLoader{
		docDir:      docDir,
		rootDir:     rootDir,
		httpClient:  client,
		sem:         make(chan struct{}, maxConcurrent),
		maxEntries:  maxEntries,
		maxBytes:    maxBytes,
		errorTTL:    errorTTL,
		now:         cfg.now,
		allowRemote: cfg.allowRemote,
		inflight:    map[string]*markdownImageLoad{},
		entries:     map[string]*list.Element{},
		lru:         list.New(),
	}
}

func (l *markdownImageLoader) nowTime() time.Time {
	if l != nil && l.now != nil {
		return l.now()
	}
	return time.Now()
}

func isRetryableMarkdownImageError(err error) bool {
	if err == nil {
		return false
	}
	return !errors.Is(err, errRemoteMarkdownImagesBlocked) &&
		!errors.Is(err, errMarkdownImageScheme) &&
		!errors.Is(err, errMarkdownImageUserinfo) &&
		!errors.Is(err, errMarkdownImageUnsafePath)
}

// SetDirs updates the document and workspace root directories under l.mu and
// clears cached entries so subsequent relative image loads resolve from the
// new location.
func (l *markdownImageLoader) SetDirs(docDir, rootDir string) int {
	if l == nil {
		return 0
	}
	docDir = filepath.Clean(docDir)
	if rootDir == "" {
		rootDir = docDir
	} else {
		rootDir = filepath.Clean(rootDir)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.docDir = docDir
	l.rootDir = rootDir
	return l.clearLocked()
}

func (l *markdownImageLoader) dirs() (docDir, rootDir string) {
	if l == nil {
		return "", ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.docDir, l.rootDir
}

func releaseImageSource(src ui.ImageSource) int {
	if bmp, ok := src.(*ui.Bitmap); ok && bmp != nil {
		bmp.ReleasePixels()
		return 1
	}
	return 0
}

// SetAllowRemote updates whether remote HTTPS images may be loaded.
// Transitioning to true clears previously blocked remote entries so open
// previews reload them; transitioning to false evicts cached remote entries
// and releases their bitmaps.
func (l *markdownImageLoader) SetAllowRemote(allowed bool) int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.allowRemote == allowed {
		return 0
	}
	l.allowRemote = allowed
	l.gen++
	released := 0
	for elem := l.lru.Back(); elem != nil; {
		prev := elem.Prev()
		e := elem.Value.(*markdownImageCacheEntry)
		if (allowed && e.blockedRemote) || (!allowed && e.isRemote) {
			l.lru.Remove(elem)
			delete(l.entries, e.key)
			l.totalBytes -= e.bytes
			released += releaseImageSource(e.src)
		}
		elem = prev
	}
	if l.totalBytes < 0 {
		l.totalBytes = 0
	}
	return released
}

// Clear drops all cached entries and releases decoded bitmap pixel buffers.
func (l *markdownImageLoader) Clear() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.clearLocked()
}

func (l *markdownImageLoader) clearLocked() int {
	l.gen++
	released := 0
	for elem := l.lru.Back(); elem != nil; elem = elem.Prev() {
		e := elem.Value.(*markdownImageCacheEntry)
		released += releaseImageSource(e.src)
	}
	l.entries = map[string]*list.Element{}
	l.lru = list.New()
	l.totalBytes = 0
	return released
}

func (l *markdownImageLoader) stats() (entries int, totalBytes int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lru.Len(), l.totalBytes
}

// Load loads the image at src. Concurrent callers for the same src share one
// in-flight load; results are cached in a bounded LRU cache.
func (l *markdownImageLoader) Load(src string) (ui.ImageSource, error) {
	l.mu.Lock()
	if elem := l.entries[src]; elem != nil {
		e := elem.Value.(*markdownImageCacheEntry)
		if e.err != nil {
			if !e.expiresAt.IsZero() && !l.nowTime().Before(e.expiresAt) {
				l.removeElemLocked(elem)
			} else {
				l.lru.MoveToFront(elem)
				img, err := e.src, e.err
				l.mu.Unlock()
				return img, err
			}
		} else if !e.isRemote && e.localPath != "" {
			gen := l.gen
			localPath, modTime, fileSize := e.localPath, e.modTime, e.fileSize
			l.mu.Unlock()
			fi, statErr := os.Stat(localPath)
			unchanged := statErr == nil && fi.Mode().IsRegular() && fi.Size() == fileSize && fi.ModTime().Equal(modTime)
			l.mu.Lock()
			if cur := l.entries[src]; cur != nil && cur.Value == e {
				if unchanged && l.gen == gen {
					l.lru.MoveToFront(cur)
					img := e.src
					l.mu.Unlock()
					return img, nil
				}
				l.removeElemLocked(cur)
			}
		} else {
			l.lru.MoveToFront(elem)
			img, err := e.src, e.err
			l.mu.Unlock()
			return img, err
		}
	}
	if in := l.inflight[src]; in != nil {
		l.mu.Unlock()
		<-in.done
		return in.src, in.err
	}
	if isHTTPOrHTTPS(src) && !l.allowRemote {
		l.putLocked(src, nil, errRemoteMarkdownImagesBlocked, markdownImageErrorOverheadBytes, true, true, localImageMeta{}, time.Time{})
		l.mu.Unlock()
		return nil, errRemoteMarkdownImagesBlocked
	}
	in := &markdownImageLoad{done: make(chan struct{})}
	l.inflight[src] = in
	gen := l.gen
	docDir, rootDir := l.docDir, l.rootDir
	allowRemote := l.allowRemote
	client := l.httpClient
	l.mu.Unlock()

	defer close(in.done)

	l.sem <- struct{}{}
	img, sizeBytes, isRemote, blockedRemote, meta, err := loadMarkdownImage(docDir, rootDir, src, allowRemote, client)
	<-l.sem

	in.src, in.err = img, err

	var expiresAt time.Time
	if isRetryableMarkdownImageError(err) {
		expiresAt = l.nowTime().Add(l.errorTTL)
	}

	l.mu.Lock()
	if l.inflight[src] == in {
		delete(l.inflight, src)
	}
	if l.gen == gen {
		if err != nil && sizeBytes <= 0 {
			sizeBytes = markdownImageErrorOverheadBytes
		}
		l.putLocked(src, img, err, sizeBytes, isRemote, blockedRemote, meta, expiresAt)
	}
	l.mu.Unlock()

	return img, err
}

func (l *markdownImageLoader) removeElemLocked(elem *list.Element) {
	e := elem.Value.(*markdownImageCacheEntry)
	l.lru.Remove(elem)
	delete(l.entries, e.key)
	l.totalBytes -= e.bytes
	if l.totalBytes < 0 {
		l.totalBytes = 0
	}
	releaseImageSource(e.src)
}

func (l *markdownImageLoader) putLocked(key string, img ui.ImageSource, err error, sizeBytes int64, isRemote, blockedRemote bool, meta localImageMeta, expiresAt time.Time) {
	if elem := l.entries[key]; elem != nil {
		old := elem.Value.(*markdownImageCacheEntry)
		l.lru.Remove(elem)
		delete(l.entries, key)
		l.totalBytes -= old.bytes
		if old.src != img {
			releaseImageSource(old.src)
		}
	}
	if sizeBytes > l.maxBytes && img != nil {
		// Single entry exceeds the entire byte budget: return it to the caller
		// without retaining it or evicting the rest of the cache.
		return
	}
	e := &markdownImageCacheEntry{
		key:           key,
		src:           img,
		err:           err,
		bytes:         sizeBytes,
		isRemote:      isRemote,
		blockedRemote: blockedRemote,
		localPath:     meta.path,
		modTime:       meta.modTime,
		fileSize:      meta.size,
		expiresAt:     expiresAt,
	}
	elem := l.lru.PushFront(e)
	l.entries[key] = elem
	l.totalBytes += sizeBytes
	for l.lru.Len() > l.maxEntries || l.totalBytes > l.maxBytes {
		victim := l.lru.Back()
		if victim == nil {
			break
		}
		ve := victim.Value.(*markdownImageCacheEntry)
		l.lru.Remove(victim)
		delete(l.entries, ve.key)
		l.totalBytes -= ve.bytes
		releaseImageSource(ve.src)
	}
	if l.totalBytes < 0 {
		l.totalBytes = 0
	}
}

func isHTTPOrHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")
}

// loadMarkdownImage reads and decodes one image: a confined relative file under
// rootDir, or a trust-gated public HTTPS URL.
func loadMarkdownImage(docDir, rootDir, src string, allowRemote bool, client *http.Client) (ui.ImageSource, int64, bool, bool, localImageMeta, error) {
	if src == "" || strings.ContainsRune(src, '\x00') {
		return nil, 0, false, false, localImageMeta{}, errMarkdownImageUnsafePath
	}
	u, err := url.Parse(src)
	if err != nil {
		return nil, 0, false, false, localImageMeta{}, err
	}
	if strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https") {
		if !allowRemote {
			return nil, 0, true, true, localImageMeta{}, errRemoteMarkdownImagesBlocked
		}
		img, sizeBytes, err := loadRemoteMarkdownImage(u, client)
		return img, sizeBytes, true, false, localImageMeta{}, err
	}
	if u.Scheme != "" {
		return nil, 0, false, false, localImageMeta{}, fmt.Errorf("%w: unsupported scheme %q", errMarkdownImageUnsafePath, u.Scheme)
	}
	img, sizeBytes, meta, err := loadLocalMarkdownImage(docDir, rootDir, src, u)
	return img, sizeBytes, false, false, meta, err
}

func loadRemoteMarkdownImage(u *url.URL, client *http.Client) (ui.ImageSource, int64, error) {
	if err := validateRemoteImageURL(u); err != nil {
		return nil, 0, err
	}
	if client == nil {
		client = markdownHTTPClient
	}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, 0, fmt.Errorf("image request: %s", resp.Status)
	}
	if resp.ContentLength > maxMarkdownImageBytes {
		return nil, 0, fmt.Errorf("image exceeds %d bytes", maxMarkdownImageBytes)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMarkdownImageBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(data) > maxMarkdownImageBytes {
		return nil, 0, fmt.Errorf("image exceeds %d bytes", maxMarkdownImageBytes)
	}
	return decodeMarkdownImage(data, u.Path, resp.Header.Get("Content-Type"))
}

func loadLocalMarkdownImage(docDir, rootDir, rawSrc string, u *url.URL) (ui.ImageSource, int64, localImageMeta, error) {
	if strings.ContainsAny(rawSrc, "\x00\\") || strings.HasPrefix(rawSrc, "//") {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}
	if u.Host != "" || u.Opaque != "" {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}
	relPath := u.Path
	if relPath == "" || strings.ContainsAny(relPath, "\x00\\") || strings.HasPrefix(relPath, "/") {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}
	nativeRel := filepath.FromSlash(relPath)
	if filepath.IsAbs(nativeRel) || filepath.VolumeName(nativeRel) != "" {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}
	// Reject Windows drive-letter prefixes (e.g. "C:foo" or "C:/foo") on all OSes.
	if len(relPath) >= 2 && ((relPath[0] >= 'A' && relPath[0] <= 'Z') || (relPath[0] >= 'a' && relPath[0] <= 'z')) && relPath[1] == ':' {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}

	if rootDir == "" {
		rootDir = docDir
	}
	rootDir = filepath.Clean(rootDir)
	docDir = filepath.Clean(docDir)
	baseRel, err := filepath.Rel(rootDir, docDir)
	if err != nil || baseRel == ".." || strings.HasPrefix(baseRel, ".."+string(filepath.Separator)) || filepath.IsAbs(baseRel) {
		rootDir = docDir
		baseRel = "."
	}

	combinedRel := relPath
	if baseRel != "." && baseRel != "" {
		combinedRel = filepath.ToSlash(baseRel) + "/" + relPath
	}
	joined, err := workspace.JoinRel(rootDir, combinedRel)
	if err != nil || joined == rootDir {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}
	relFromRoot, err := filepath.Rel(rootDir, joined)
	if err != nil || relFromRoot == "." || relFromRoot == "" || relFromRoot == ".." || strings.HasPrefix(relFromRoot, ".."+string(filepath.Separator)) || filepath.IsAbs(relFromRoot) {
		return nil, 0, localImageMeta{}, errMarkdownImageUnsafePath
	}

	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, 0, localImageMeta{}, err
	}
	defer root.Close()

	// Stat before Open so a FIFO/named pipe cannot block open(O_RDONLY)
	// waiting for a writer; re-stat the opened handle below to guard TOCTOU.
	if preInfo, err := root.Stat(relFromRoot); err != nil {
		return nil, 0, localImageMeta{}, err
	} else if !preInfo.Mode().IsRegular() {
		return nil, 0, localImageMeta{}, errMarkdownImageNotRegular
	} else if preInfo.Size() > maxMarkdownImageBytes {
		return nil, 0, localImageMeta{}, fmt.Errorf("image exceeds %d bytes", maxMarkdownImageBytes)
	}

	f, err := root.Open(relFromRoot)
	if err != nil {
		return nil, 0, localImageMeta{}, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return nil, 0, localImageMeta{}, err
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, localImageMeta{}, errMarkdownImageNotRegular
	}
	if fi.Size() > maxMarkdownImageBytes {
		return nil, 0, localImageMeta{}, fmt.Errorf("image exceeds %d bytes", maxMarkdownImageBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMarkdownImageBytes+1))
	if err != nil {
		return nil, 0, localImageMeta{}, err
	}
	if len(data) > maxMarkdownImageBytes {
		return nil, 0, localImageMeta{}, fmt.Errorf("image exceeds %d bytes", maxMarkdownImageBytes)
	}
	img, sizeBytes, err := decodeMarkdownImage(data, relFromRoot, "")
	if err != nil {
		return nil, 0, localImageMeta{}, err
	}
	return img, sizeBytes, localImageMeta{
		path:    joined,
		modTime: fi.ModTime(),
		size:    fi.Size(),
	}, nil
}

func isSVGPayload(data []byte, extPath, contentType string) bool {
	if strings.EqualFold(filepath.Ext(extPath), ".svg") {
		return true
	}
	if strings.Contains(strings.ToLower(contentType), "image/svg+xml") {
		return true
	}
	trimmed := strings.TrimSpace(string(data[:min(len(data), 512)]))
	if strings.HasPrefix(trimmed, "<svg") {
		return true
	}
	if strings.HasPrefix(trimmed, "<?xml") && strings.Contains(trimmed, "<svg") {
		return true
	}
	return false
}

func decodeMarkdownImage(data []byte, extPath, contentType string) (ui.ImageSource, int64, error) {
	budgets := preview.DefaultBudgets()
	if isSVGPayload(data, extPath, contentType) {
		if err := preview.CheckSVG(data, budgets); err != nil {
			return nil, 0, err
		}
		svg, err := ui.ParseSVG(data)
		if err != nil {
			return nil, 0, err
		}
		sz := max(int64(len(data)), int64(1024))
		return svg, sz, nil
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("cannot decode image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > budgets.MaxPixelArea {
		return nil, 0, fmt.Errorf("%w: image dimensions %dx%d exceed %d pixels", preview.ErrBudgetExceeded, cfg.Width, cfg.Height, budgets.MaxPixelArea)
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot decode image: %w", err)
	}
	w, h := bmp.Size()
	sz := int64(w) * int64(h) * 4
	if sz <= 0 {
		sz = max(int64(len(data)), int64(1024))
	}
	return bmp, sz, nil
}
