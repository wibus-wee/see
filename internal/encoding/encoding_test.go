package encoding

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
