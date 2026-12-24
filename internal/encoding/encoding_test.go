package encoding

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

func TestDetectAndDecodeChainAndMostlyUTF8Guard(t *testing.T) {
	// 1. Construct 1 MiB+ valid multi-byte CJK UTF-8 with 2 corrupted bytes:
	// Mostly-UTF-8 guard MUST activate (>= 8:1) and refuse legacy fallback & writes.
	chunk := strings.Repeat("中文编程测试", 1000)
	corrupted := append([]byte(chunk), 0x80, 0x81)
	res := DetectAndDecode(corrupted, "zh-Hans")
	if res.Spec.Charset != CharsetUTF8Lossy {
		t.Fatalf("charset = %q, want %q", res.Spec.Charset, CharsetUTF8Lossy)
	}
	if res.Writable || !res.Lossy {
		t.Fatalf("expected Lossy read-only result, got writable=%v lossy=%v", res.Writable, res.Lossy)
	}

	// 2. Unmarked UTF-16LE (no BOM) detection & lossless encode verification.
	u16enc := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder()
	raw16, _, err := transform.Bytes(u16enc, []byte("package main\nfunc hello() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	res16 := DetectAndDecode(raw16, "en")
	if res16.Spec.Charset != CharsetUTF16LE || res16.Spec.BOM || !res16.Writable || res16.Binary {
		t.Fatalf("unmarked UTF-16LE detect = %+v", res16)
	}
	if !strings.Contains(res16.Text, "func hello()") {
		t.Fatalf("unexpected UTF-16LE text: %q", res16.Text)
	}

	// 3. GBK sample starting after 40 KiB ASCII should promote to GB18030 and decode losslessly.
	gbkEnc := simplifiedchinese.GBK.NewEncoder()
	cjkBytes, _, err := transform.Bytes(gbkEnc, []byte("你好世界编码测试"))
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.Repeat("// ascii header comment line\n", 1500) // ~43.5 KiB ASCII before first non-ASCII
	full := append([]byte(prefix), cjkBytes...)
	resGB := DetectAndDecode(full, "zh-Hans")
	if resGB.Spec.Charset != CharsetGB18030 || !resGB.Writable || resGB.Lossy {
		t.Fatalf("expected GB18030 writable result after ASCII prefix, got %+v", resGB)
	}
	if !strings.HasSuffix(resGB.Text, "你好世界编码测试") {
		t.Fatalf("decoded suffix mismatch")
	}

	// 4. Re-encoding check rejects unrepresentable runes on EncodeStream instead of silent corruption.
	var dst bytes.Buffer
	err = EncodeStream(strings.NewReader("emoji 🚀 cannot fit in Win1252"), &dst, Spec{Charset: CharsetWin1252})
	if !errors.Is(err, ErrUnrepresentable) {
		t.Fatalf("expected ErrUnrepresentable, got %v", err)
	}
}

func TestStrictLineEndingsIgnoreFormFeedAndVT(t *testing.T) {
	// Source containing VT (0x0B), FF (0x0C), U+2028 must count only LF/CR/CRLF.
	src := []byte("line1\nline2\fstill2\x0bstill2\r\nline3\rline4")
	st := CountLineEnds(src)
	if st.LF != 1 || st.CRLF != 1 || st.CR != 1 {
		t.Fatalf("CountLineEnds = %+v, want {LF:1 CR:1 CRLF:1}", st)
	}
}

func TestProbeFileSplitUTF8AtBoundary(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bigutf8.txt")
	// Craft > 256 KiB file where a 3-byte UTF-8 rune ("中") sits across the 256 KiB probe boundary.
	data := strings.Repeat("a", (256<<10)-1) + "中文结尾\n"
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, writable, binary, err := ProbeFile(p, "zh-Hans")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Charset != CharsetUTF8 || !writable || binary {
		t.Fatalf("ProbeFile split multi-byte got (%+v, writable=%v, binary=%v)", spec, writable, binary)
	}
}

type chunkedReader struct {
	data      []byte
	chunkSize int
	pos       int
}

func (c *chunkedReader) Read(p []byte) (int, error) {
	if c.pos >= len(c.data) {
		return 0, io.EOF
	}
	n := min(len(p), c.chunkSize, len(c.data)-c.pos)
	copy(p, c.data[c.pos:c.pos+n])
	c.pos += n
	return n, nil
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

type failAfterWriter struct {
	limit int
	wrote int
	err   error
}

func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.wrote >= w.limit {
		return 0, w.err
	}
	rem := w.limit - w.wrote
	if len(p) > rem {
		w.wrote += rem
		return rem, w.err
	}
	w.wrote += len(p)
	return len(p), nil
}

func TestDecodeEncodeStreamAllCharsets(t *testing.T) {
	cases := []struct {
		name      string
		spec      Spec
		text      string
		wantBOM   []byte
		skipEmpty bool
	}{
		{"UTF-8 plain", Spec{Charset: CharsetUTF8}, "hello 世界 🚀\nline2", nil, false},
		{"UTF-8 with BOM", Spec{Charset: CharsetUTF8, BOM: true}, "hello 世界\n", bomUTF8, false},
		{"UTF-16LE no BOM", Spec{Charset: CharsetUTF16LE}, "package main\n// 你好\n", nil, false},
		{"UTF-16LE with BOM", Spec{Charset: CharsetUTF16LE, BOM: true}, "hello UTF-16LE 世界", bomUTF16LE, false},
		{"UTF-16BE no BOM", Spec{Charset: CharsetUTF16BE}, "package main\n// 世界\n", nil, false},
		{"UTF-16BE with BOM", Spec{Charset: CharsetUTF16BE, BOM: true}, "hello UTF-16BE 世界", bomUTF16BE, false},
		{"GB18030", Spec{Charset: CharsetGB18030}, "你好世界，GB18030 编码测试 123\n", nil, false},
		{"Big5", Spec{Charset: CharsetBig5}, "繁體中文測試 Big5\n", nil, false},
		{"Shift-JIS", Spec{Charset: CharsetShiftJIS}, "こんにちは世界 Shift_JIS\n", nil, false},
		{"EUC-JP", Spec{Charset: CharsetEUCJP}, "日本語テスト EUC-JP\n", nil, false},
		{"EUC-KR", Spec{Charset: CharsetEUCKR}, "안녕하세요 세계 EUC-KR\n", nil, false},
		{"Windows-1252", Spec{Charset: CharsetWin1252}, "café naïve € — Windows-1252\n", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var encoded bytes.Buffer
			if err := EncodeStream(strings.NewReader(tc.text), &encoded, tc.spec); err != nil {
				t.Fatalf("EncodeStream(%+v) error: %v", tc.spec, err)
			}
			if len(tc.wantBOM) > 0 && !bytes.HasPrefix(encoded.Bytes(), tc.wantBOM) {
				t.Fatalf("encoded bytes missing BOM %x: got prefix %x", tc.wantBOM, encoded.Bytes()[:min(4, encoded.Len())])
			}

			var decoded bytes.Buffer
			if err := DecodeStream(bytes.NewReader(encoded.Bytes()), &decoded, tc.spec); err != nil {
				t.Fatalf("DecodeStream(%+v) error: %v", tc.spec, err)
			}
			if decoded.String() != tc.text {
				t.Fatalf("round-trip mismatch:\n got: %q\nwant: %q", decoded.String(), tc.text)
			}
		})
	}
}

func TestDecodeStreamUTF8LossyAndChunkBoundaries(t *testing.T) {
	// Multi-byte UTF-8 runes split across tiny chunk boundaries must NOT be corrupted.
	validText := "ASCII-中文-日本語-한국어-🚀-end"
	var out bytes.Buffer
	err := DecodeStream(&chunkedReader{data: []byte(validText), chunkSize: 2}, &out, Spec{Charset: CharsetUTF8Lossy})
	if err != nil {
		t.Fatalf("DecodeStream lossy chunked valid UTF-8: %v", err)
	}
	if out.String() != validText {
		t.Fatalf("chunk-split valid UTF-8 corrupted: got %q, want %q", out.String(), validText)
	}

	// Leading UTF-8 BOM stripped + invalid bytes replaced + trailing incomplete rune at EOF replaced.
	raw := append([]byte{}, bomUTF8...)
	raw = append(raw, []byte("ok-")...)
	raw = append(raw, 0xff, 0xfe) // invalid bytes
	raw = append(raw, []byte("-中-")...)
	raw = append(raw, 0xe4, 0xb8) // incomplete 3-byte rune at EOF
	out.Reset()
	if err := DecodeStream(&chunkedReader{data: raw, chunkSize: 3}, &out, Spec{Charset: CharsetUTF8Lossy, BOM: true}); err != nil {
		t.Fatalf("DecodeStream lossy with BOM and trailing incomplete rune: %v", err)
	}
	if !utf8.ValidString(out.String()) {
		t.Fatalf("DecodeStream lossy output is not valid UTF-8: %q", out.String())
	}
	if !strings.HasPrefix(out.String(), "ok-") || !strings.Contains(out.String(), "-中-") || !strings.HasSuffix(out.String(), "\uFFFD") {
		t.Fatalf("unexpected lossy output: %q", out.String())
	}

	// Empty charset behaves like lossy UTF-8 stream in DecodeStream and UTF-8 in EncodeStream.
	out.Reset()
	if err := DecodeStream(bytes.NewReader([]byte("abc\x80def")), &out, Spec{Charset: ""}); err != nil {
		t.Fatalf("DecodeStream empty charset: %v", err)
	}
	if out.String() != "abc\uFFFDdef" {
		t.Fatalf("empty charset decode = %q, want %q", out.String(), "abc\uFFFDdef")
	}
	out.Reset()
	if err := EncodeStream(strings.NewReader("plain"), &out, Spec{Charset: ""}); err != nil {
		t.Fatalf("EncodeStream empty charset: %v", err)
	}
	if out.String() != "plain" {
		t.Fatalf("empty charset encode = %q, want %q", out.String(), "plain")
	}

	// Reader and writer error propagation in DecodeStream.
	readBoom := errors.New("read failed")
	if err := DecodeStream(errReader{err: readBoom}, io.Discard, Spec{Charset: CharsetUTF8Lossy}); !errors.Is(err, readBoom) {
		t.Fatalf("expected read error propagation, got %v", err)
	}
	writeBoom := errors.New("write failed")
	if err := DecodeStream(strings.NewReader("hello"), &failAfterWriter{limit: 0, err: writeBoom}, Spec{Charset: CharsetUTF8Lossy}); !errors.Is(err, writeBoom) {
		t.Fatalf("expected write error propagation, got %v", err)
	}
}

func TestDecodeEncodeStreamErrorsAndUnrepresentable(t *testing.T) {
	// Unsupported charsets.
	if err := DecodeStream(strings.NewReader("abc"), io.Discard, Spec{Charset: Charset("NO-SUCH-CHARSET")}); err == nil {
		t.Fatal("DecodeStream accepted unsupported charset")
	}
	if err := EncodeStream(strings.NewReader("abc"), io.Discard, Spec{Charset: Charset("NO-SUCH-CHARSET")}); err == nil {
		t.Fatal("EncodeStream accepted unsupported charset")
	}
	if err := DecodeStream(strings.NewReader("abc"), io.Discard, Spec{Charset: CharsetBinary}); err == nil {
		t.Fatal("DecodeStream accepted Binary charset")
	}
	if err := EncodeStream(strings.NewReader("abc"), io.Discard, Spec{Charset: CharsetBinary}); err == nil {
		t.Fatal("EncodeStream accepted Binary charset")
	}

	// Lossy read-only refusal in EncodeStream.
	if err := EncodeStream(strings.NewReader("abc"), io.Discard, Spec{Charset: CharsetUTF8Lossy}); err == nil {
		t.Fatal("EncodeStream allowed overwriting in CharsetUTF8Lossy")
	}

	// ErrUnrepresentable across legacy charsets.
	for _, cs := range []Charset{CharsetWin1252, CharsetShiftJIS, CharsetBig5, CharsetEUCJP, CharsetEUCKR} {
		var dst bytes.Buffer
		err := EncodeStream(strings.NewReader("emoji 🚀"), &dst, Spec{Charset: cs})
		if !errors.Is(err, ErrUnrepresentable) {
			t.Errorf("EncodeStream(%q) with emoji = %v, want ErrUnrepresentable", cs, err)
		}
	}

	// Writer errors on BOM writes in EncodeStream.
	writeErr := errors.New("disk full")
	for _, spec := range []Spec{
		{Charset: CharsetUTF8, BOM: true},
		{Charset: CharsetUTF16LE, BOM: true},
		{Charset: CharsetUTF16BE, BOM: true},
	} {
		err := EncodeStream(strings.NewReader("hi"), &failAfterWriter{limit: 0, err: writeErr}, spec)
		if !errors.Is(err, writeErr) {
			t.Errorf("EncodeStream(%+v) BOM write error = %v, want %v", spec, err, writeErr)
		}
	}
}

func TestCandidateCharsetsPromoteAndCharsetEncoding(t *testing.T) {
	candCases := []struct {
		hint      string
		wantFirst Charset
	}{
		{"zh-Hant", CharsetBig5},
		{"zh_TW.UTF-8", CharsetBig5},
		{"zh-TW", CharsetBig5},
		{"zh_HK", CharsetBig5},
		{"zh-Hans", CharsetGB18030},
		{"zh_CN", CharsetGB18030},
		{"ja_JP", CharsetShiftJIS},
		{"ko_KR", CharsetEUCKR},
		{"en_US", CharsetGB18030},
		{"", CharsetGB18030},
	}
	for _, tc := range candCases {
		got := candidateCharsets(tc.hint)
		if len(got) == 0 || got[0] != tc.wantFirst {
			t.Errorf("candidateCharsets(%q) = %v, want first %q", tc.hint, got, tc.wantFirst)
		}
	}

	// promoteCharset
	if got := promoteCharset("GBK"); got != CharsetGB18030 {
		t.Errorf("promoteCharset(GBK) = %q, want %q", got, CharsetGB18030)
	}
	if got := promoteCharset("GB2312"); got != CharsetGB18030 {
		t.Errorf("promoteCharset(GB2312) = %q, want %q", got, CharsetGB18030)
	}
	if got := promoteCharset(CharsetShiftJIS); got != CharsetShiftJIS {
		t.Errorf("promoteCharset(Shift_JIS) = %q, want %q", got, CharsetShiftJIS)
	}

	// charsetEncoding
	for _, cs := range []Charset{CharsetUTF8, CharsetUTF8Lossy, CharsetBinary, Charset("unknown")} {
		if got := charsetEncoding(Spec{Charset: cs}); got != nil {
			t.Errorf("charsetEncoding(%q) = %v, want nil", cs, got)
		}
	}
	for _, spec := range []Spec{
		{Charset: CharsetUTF16LE, BOM: false},
		{Charset: CharsetUTF16LE, BOM: true},
		{Charset: CharsetUTF16BE, BOM: false},
		{Charset: CharsetUTF16BE, BOM: true},
		{Charset: CharsetGB18030},
		{Charset: CharsetBig5},
		{Charset: CharsetShiftJIS},
		{Charset: CharsetEUCJP},
		{Charset: CharsetEUCKR},
		{Charset: CharsetWin1252},
	} {
		if got := charsetEncoding(spec); got == nil {
			t.Errorf("charsetEncoding(%+v) = nil, want non-nil", spec)
		}
	}
}

func TestDecodeUTF16AndVerifyLosslessDecode(t *testing.T) {
	// decodeUTF16 with invalid charset returns lossy.
	badCS := decodeUTF16([]byte{0x41, 0x00}, Charset("invalid"), false)
	if !badCS.Lossy || badCS.Spec.Charset != CharsetUTF8Lossy {
		t.Fatalf("decodeUTF16(invalid) = %+v", badCS)
	}

	// decodeUTF16 with valid UTF-16BE.
	beEnc := unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewEncoder()
	beBytes, _, err := transform.Bytes(beEnc, []byte("hello BE"))
	if err != nil {
		t.Fatal(err)
	}
	okBE := decodeUTF16(beBytes, CharsetUTF16BE, true)
	if !okBE.Writable || okBE.Lossy || !okBE.Spec.BOM || okBE.Text != "hello BE" {
		t.Fatalf("decodeUTF16(BE valid) = %+v", okBE)
	}

	// decodeUTF16 with truncated odd byte fails lossless re-encode check.
	oddLE := []byte{'a', 0x00, 'b'}
	lossyOdd := decodeUTF16(oddLE, CharsetUTF16LE, false)
	if lossyOdd.Writable || !lossyOdd.Lossy {
		t.Fatalf("decodeUTF16(odd bytes) = %+v, want Lossy read-only", lossyOdd)
	}

	// decodeUTF16 with lone high surrogate fails lossless re-encode check.
	loneSurrogate := []byte{0x00, 0xD8, 'a', 0x00}
	lossySurr := decodeUTF16(loneSurrogate, CharsetUTF16LE, false)
	if lossySurr.Writable || !lossySurr.Lossy {
		t.Fatalf("decodeUTF16(lone surrogate) = %+v, want Lossy read-only", lossySurr)
	}

	// verifyLosslessDecode
	if _, ok := verifyLosslessDecode([]byte("abc"), CharsetUTF8); ok {
		t.Error("verifyLosslessDecode(UTF-8) = true, want false (nil encoding)")
	}
	gbEnc := simplifiedchinese.GB18030.NewEncoder()
	gbBytes, _, err := transform.Bytes(gbEnc, []byte("测试"))
	if err != nil {
		t.Fatal(err)
	}
	if decoded, ok := verifyLosslessDecode(gbBytes, CharsetGB18030); !ok || decoded != "测试" {
		t.Errorf("verifyLosslessDecode(GB18030) = (%q, %v), want (%q, true)", decoded, ok, "测试")
	}
	// Invalid byte sequence for Shift-JIS (0x80 is undefined in Shift-JIS).
	if _, ok := verifyLosslessDecode([]byte{0x80, 0x80}, CharsetShiftJIS); ok {
		t.Error("verifyLosslessDecode(invalid Shift-JIS) = true, want false")
	}
}

func TestDetectAndDecodeEdgeCasesAndHelpers(t *testing.T) {
	// UTF-8 with BOM (valid).
	resBOM := DetectAndDecode(append(append([]byte{}, bomUTF8...), "hello\n"...), "")
	if resBOM.Spec.Charset != CharsetUTF8 || !resBOM.Spec.BOM || !resBOM.Writable || resBOM.Text != "hello\n" {
		t.Fatalf("UTF-8 BOM valid = %+v", resBOM)
	}

	// UTF-8 with BOM (invalid body -> lossy read-only).
	resBadBOM := DetectAndDecode(append(append([]byte{}, bomUTF8...), 0xff, 'a'), "")
	if resBadBOM.Spec.Charset != CharsetUTF8Lossy || !resBadBOM.Spec.BOM || resBadBOM.Writable || !resBadBOM.Lossy {
		t.Fatalf("UTF-8 BOM invalid = %+v", resBadBOM)
	}

	// UTF-16LE and UTF-16BE with BOM.
	leBytes, _, _ := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder(), []byte("abc"))
	resLE := DetectAndDecode(append(append([]byte{}, bomUTF16LE...), leBytes...), "")
	if resLE.Spec.Charset != CharsetUTF16LE || !resLE.Spec.BOM || !resLE.Writable || resLE.Text != "abc" {
		t.Fatalf("UTF-16LE BOM = %+v", resLE)
	}
	beBytes, _, _ := transform.Bytes(unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewEncoder(), []byte("abc"))
	resBE := DetectAndDecode(append(append([]byte{}, bomUTF16BE...), beBytes...), "")
	if resBE.Spec.Charset != CharsetUTF16BE || !resBE.Spec.BOM || !resBE.Writable || resBE.Text != "abc" {
		t.Fatalf("UTF-16BE BOM = %+v", resBE)
	}

	// Unmarked UTF-16BE.
	beLong, _, _ := transform.Bytes(unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewEncoder(), []byte("hello world from utf16be\n"))
	resUnmarkedBE := DetectAndDecode(beLong, "")
	if resUnmarkedBE.Spec.Charset != CharsetUTF16BE || resUnmarkedBE.Spec.BOM || !resUnmarkedBE.Writable {
		t.Fatalf("unmarked UTF-16BE = %+v", resUnmarkedBE)
	}

	// Binary NUL byte detection.
	resBin := DetectAndDecode([]byte{0x89, 'P', 'N', 'G', 0x00, 0x01, 0x02}, "")
	if !resBin.Binary || resBin.Spec.Charset != CharsetBinary || resBin.Writable {
		t.Fatalf("binary detect = %+v", resBin)
	}

	// SniffUTF16WithoutBOM edge cases.
	if _, ok := SniffUTF16WithoutBOM([]byte{'a', 0, 'b', 0}, 5); ok {
		t.Error("SniffUTF16WithoutBOM accepted odd totalLen")
	}
	if _, ok := SniffUTF16WithoutBOM([]byte{'a', 0}, 2); ok {
		t.Error("SniffUTF16WithoutBOM accepted head < 4 bytes")
	}
	if _, ok := SniffUTF16WithoutBOM([]byte("plain ascii text without nuls"), 29); ok {
		t.Error("SniffUTF16WithoutBOM matched plain ASCII")
	}
	// Long UTF-16LE head (> 512 bytes) exercises sample cap.
	longLE := make([]byte, 600)
	for i := 0; i < len(longLE); i += 2 {
		longLE[i] = 'a'
	}
	if cs, ok := SniffUTF16WithoutBOM(longLE, int64(len(longLE))); !ok || cs != CharsetUTF16LE {
		t.Errorf("SniffUTF16WithoutBOM(>512 LE) = (%q, %v), want (UTF-16LE, true)", cs, ok)
	}

	// SampleFromFirstNonASCII edge cases.
	shortASCII := []byte("hello world")
	if got := SampleFromFirstNonASCII(shortASCII); !bytes.Equal(got, shortASCII) {
		t.Errorf("SampleFromFirstNonASCII(short ASCII) mismatch")
	}
	longASCII := bytes.Repeat([]byte("a"), 40<<10)
	if got := SampleFromFirstNonASCII(longASCII); len(got) != 32<<10 {
		t.Errorf("SampleFromFirstNonASCII(long ASCII) len = %d, want %d", len(got), 32<<10)
	}

	// Fallback lossy when no legacy candidate can decode losslessly (0x81 is unassigned in Win1252 and invalid as single byte in CJK).
	resFallback := DetectAndDecode([]byte{0x81, 0x8d, 0x8f, 0x90, 0x9d}, "en")
	if resFallback.Spec.Charset != CharsetUTF8Lossy || resFallback.Writable || !resFallback.Lossy {
		t.Fatalf("fallback lossy = %+v", resFallback)
	}
}

func TestProbeFileAllBranches(t *testing.T) {
	dir := t.TempDir()

	// Non-existent file returns error.
	if _, _, _, err := ProbeFile(filepath.Join(dir, "missing.txt"), ""); err == nil {
		t.Fatal("ProbeFile(missing) expected error")
	}

	// Large UTF-8 with BOM split across 256 KiB boundary.
	pBOM := filepath.Join(dir, "big_bom.txt")
	bomData := append(append([]byte{}, bomUTF8...), bytes.Repeat([]byte("a"), (256<<10)-4)...)
	bomData = append(bomData, []byte("中文\n")...)
	if err := os.WriteFile(pBOM, bomData, 0o600); err != nil {
		t.Fatal(err)
	}
	spec, writable, binary, err := ProbeFile(pBOM, "")
	if err != nil || spec.Charset != CharsetUTF8 || !spec.BOM || !writable || binary {
		t.Fatalf("ProbeFile(big UTF-8 BOM) = (%+v, writable=%v, binary=%v, err=%v)", spec, writable, binary, err)
	}

	// Unmarked UTF-16LE file.
	pU16 := filepath.Join(dir, "unmarked_u16le.txt")
	u16Data, _, err := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder(), []byte("hello world from utf16le\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pU16, u16Data, 0o600); err != nil {
		t.Fatal(err)
	}
	spec, writable, binary, err = ProbeFile(pU16, "")
	if err != nil || spec.Charset != CharsetUTF16LE || spec.BOM || !writable || binary {
		t.Fatalf("ProbeFile(unmarked UTF-16LE) = (%+v, writable=%v, binary=%v, err=%v)", spec, writable, binary, err)
	}

	// Binary file.
	pBin := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(pBin, []byte{0x00, 0x01, 0x02, 0x03, 0x04}, 0o600); err != nil {
		t.Fatal(err)
	}
	spec, writable, binary, err = ProbeFile(pBin, "")
	if err != nil || spec.Charset != CharsetBinary || writable || !binary {
		t.Fatalf("ProbeFile(binary) = (%+v, writable=%v, binary=%v, err=%v)", spec, writable, binary, err)
	}

	// Legacy GB18030 file.
	pGB := filepath.Join(dir, "gb.txt")
	gbData, _, err := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), []byte("中文GB18030文件内容\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pGB, gbData, 0o600); err != nil {
		t.Fatal(err)
	}
	spec, writable, binary, err = ProbeFile(pGB, "zh-Hans")
	if err != nil || spec.Charset != CharsetGB18030 || !writable || binary {
		t.Fatalf("ProbeFile(GB18030) = (%+v, writable=%v, binary=%v, err=%v)", spec, writable, binary, err)
	}

	// Verify trimTrailingIncompleteUTF8 on empty slice.
	if got := trimTrailingIncompleteUTF8(nil); got != 0 {
		t.Fatalf("trimTrailingIncompleteUTF8(nil) = %d, want 0", got)
	}
}

// FuzzDecodeEncodeStream follows docs/specs/conformance/lane-e-fuzzing.md:
// inputs are bounded to 8 KiB, structured over all supported charsets and
// chunk sizes, and assert panic-free streaming, valid UTF-8 on lossy decode,
// and lossless round-trips whenever EncodeStream succeeds on valid UTF-8.
func FuzzDecodeEncodeStream(f *testing.F) {
	f.Add(uint8(0), false, uint8(7), []byte("hello world\n"))
	f.Add(uint8(0), true, uint8(3), []byte("你好世界 🚀\r\nline2"))
	f.Add(uint8(1), true, uint8(2), []byte{0xef, 0xbb, 0xbf, 'a', 0xff, 0xe4, 0xb8, 0xad, 0xe4})
	f.Add(uint8(2), true, uint8(5), []byte("UTF-16LE roundtrip 中文"))
	f.Add(uint8(3), false, uint8(4), []byte("UTF-16BE roundtrip 日本語"))
	f.Add(uint8(4), false, uint8(9), []byte("GB18030 中文测试"))
	f.Add(uint8(5), false, uint8(6), []byte("Big5 繁體中文"))
	f.Add(uint8(6), false, uint8(8), []byte("Shift_JIS こんにちは"))
	f.Add(uint8(7), false, uint8(8), []byte("EUC-JP 日本語"))
	f.Add(uint8(8), false, uint8(8), []byte("EUC-KR 안녕하세요"))
	f.Add(uint8(9), false, uint8(8), []byte("Win1252 café €"))

	allCharsets := []Charset{
		CharsetUTF8,
		CharsetUTF8Lossy,
		CharsetUTF16LE,
		CharsetUTF16BE,
		CharsetGB18030,
		CharsetBig5,
		CharsetShiftJIS,
		CharsetEUCJP,
		CharsetEUCKR,
		CharsetWin1252,
	}

	f.Fuzz(func(t *testing.T, charsetIdx uint8, bom bool, chunkSize uint8, data []byte) {
		// Budget: cap payload at 8 KiB per lane-e-fuzzing.md.
		if len(data) > 8192 {
			data = data[:8192]
		}
		cs := allCharsets[int(charsetIdx)%len(allCharsets)]
		spec := Spec{Charset: cs, BOM: bom}
		csz := int(chunkSize)%64 + 1

		// 1. DecodeStream on arbitrary raw bytes must never panic.
		var rawDecoded bytes.Buffer
		err := DecodeStream(&chunkedReader{data: data, chunkSize: csz}, &rawDecoded, spec)
		if cs == CharsetUTF8Lossy {
			if err != nil {
				t.Fatalf("DecodeStream(UTF8Lossy) unexpected error: %v", err)
			}
			if !utf8.Valid(rawDecoded.Bytes()) {
				t.Fatalf("DecodeStream(UTF8Lossy) produced invalid UTF-8")
			}
			return
		}

		// 2. For valid UTF-8 inputs, if EncodeStream succeeds, DecodeStream must
		// round-trip losslessly back to the exact original bytes.
		if !utf8.Valid(data) {
			return
		}
		// Skip UTF-8/UTF-16 inputs that already start with a literal U+FEFF BOM
		// when spec.BOM is false, or when spec.BOM is true and data starts with BOM
		// (since BOM stripping consumes one leading BOM).
		if bom && bytes.HasPrefix(data, bomUTF8) {
			return
		}
		var encoded bytes.Buffer
		if err := EncodeStream(bytes.NewReader(data), &encoded, spec); err != nil {
			return
		}
		var roundTripped bytes.Buffer
		if err := DecodeStream(&chunkedReader{data: encoded.Bytes(), chunkSize: csz}, &roundTripped, spec); err != nil {
			t.Fatalf("DecodeStream failed after successful EncodeStream(%+v): %v", spec, err)
		}
		if !bytes.Equal(roundTripped.Bytes(), data) {
			t.Fatalf("lossless round-trip mismatch for %+v: got %q, want %q", spec, roundTripped.Bytes(), data)
		}
	})
}
