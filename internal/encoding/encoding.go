// Package encoding implements deterministic charset detection, damage guards,
// full-file lossless verification, and streaming transcoding for See.
package encoding

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	xenc "golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// Charset identifies a text encoding resolved for opening or saving a file.
type Charset string

const (
	CharsetUTF8      Charset = "UTF-8"
	CharsetUTF8Lossy Charset = "UTF-8 (Lossy)"
	CharsetUTF16LE   Charset = "UTF-16LE"
	CharsetUTF16BE   Charset = "UTF-16BE"
	CharsetGB18030   Charset = "GB18030"
	CharsetBig5      Charset = "Big5"
	CharsetShiftJIS  Charset = "Shift_JIS"
	CharsetEUCJP     Charset = "EUC-JP"
	CharsetEUCKR     Charset = "EUC-KR"
	CharsetWin1252   Charset = "Windows-1252"
	CharsetBinary    Charset = "Binary"
)

// Spec describes an encoding plus whether a leading BOM should be emitted on save.
type Spec struct {
	Charset Charset
	BOM     bool
}

// Result holds decoded UTF-8 text and classification metadata.
type Result struct {
	Spec     Spec
	Text     string
	Writable bool
	Lossy    bool
	Binary   bool
	LineEnds LineEndStats
}

// LineEndStats tracks strict line-ending occurrences (only LF, CR, CRLF).
type LineEndStats struct {
	LF   int64
	CR   int64
	CRLF int64
}

// ErrUnrepresentable indicates target encoding cannot encode one or more runes.
var ErrUnrepresentable = errors.New("document contains characters unrepresentable in target encoding")

var (
	bomUTF8    = []byte{0xef, 0xbb, 0xbf}
	bomUTF16LE = []byte{0xff, 0xfe}
	bomUTF16BE = []byte{0xfe, 0xff}
)

// CountLineEnds counts strict logical line breaks (\r\n, \r, \n) in b.
// Control characters such as VT (0x0B), FF (0x0C), U+2028, U+2029 are ignored
// so line numbering matches compiler diagnostics, Git diffs, and ripgrep.
func CountLineEnds(b []byte) LineEndStats {
	var st LineEndStats
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\n':
			st.LF++
		case '\r':
			if i+1 < len(b) && b[i+1] == '\n' {
				st.CRLF++
				i++
			} else {
				st.CR++
			}
		}
	}
	return st
}

// SniffUTF16WithoutBOM detects unmarked UTF-16LE/BE using NUL-byte alternation
// in the first up-to-512 bytes when the total length is even.
func SniffUTF16WithoutBOM(head []byte, totalLen int64) (Charset, bool) {
	if totalLen > 0 && totalLen%2 != 0 {
		return "", false
	}
	sample := head
	if len(sample) > 512 {
		sample = sample[:512]
	}
	if len(sample) < 4 {
		return "", false
	}
	if len(sample)%2 != 0 {
		sample = sample[:len(sample)-1]
	}
	pairs := len(sample) / 2
	evenNul, oddNul := 0, 0
	for i := 0; i+1 < len(sample); i += 2 {
		if sample[i] == 0 && sample[i+1] != 0 {
			evenNul++
		} else if sample[i] != 0 && sample[i+1] == 0 {
			oddNul++
		}
	}
	// Require strong alternating NUL pattern (>= 60% pairs in one polarity, ~0 in the other).
	if oddNul*10 >= pairs*6 && evenNul*10 <= pairs {
		return CharsetUTF16LE, true
	}
	if evenNul*10 >= pairs*6 && oddNul*10 <= pairs {
		return CharsetUTF16BE, true
	}
	return "", false
}

// ShouldGuardMostlyUTF8 counts valid multi-byte UTF-8 sequences versus invalid
// byte runs and triggers the read-only guard when valid multi-byte >= 8*bad.
func ShouldGuardMostlyUTF8(b []byte) (guard bool, goodMulti, badSeq int) {
	for i := 0; i < len(b); {
		if b[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, w := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && w == 1 {
			badSeq++
			i++
			continue
		}
		if w > 1 {
			goodMulti++
		}
		i += w
	}
	return goodMulti > 0 && goodMulti >= 8*badSeq, goodMulti, badSeq
}

// SampleFromFirstNonASCII returns a bounded slice (>= 32 KiB after the first
// non-ASCII byte when available) beginning at the start of that byte's line.
func SampleFromFirstNonASCII(data []byte) []byte {
	const postWindow = 32 << 10
	first := -1
	for i, c := range data {
		if c >= utf8.RuneSelf {
			first = i
			break
		}
	}
	if first < 0 {
		if len(data) > postWindow {
			return data[:postWindow]
		}
		return data
	}
	lineStart := 0
	for i := first - 1; i >= 0; i-- {
		if data[i] == '\n' || data[i] == '\r' {
			lineStart = i + 1
			break
		}
	}
	end := min(len(data), first+postWindow)
	return data[lineStart:end]
}

// DetectAndDecode inspects data according to SPEC-010's 6-step deterministic chain:
// 1. BOM / unmarked UTF-16 sniff + binary NUL check;
// 2. Strict UTF-8 validation;
// 3. Mostly-UTF-8 >= 8:1 guard (prevents wrong legacy codepage guesses);
// 4. Line-aligned >= 32 KiB sample + locale hint legacy candidates;
// 5. Compatible superset promotion (e.g. GBK -> GB18030);
// 6. Full-file lossless round-trip verification before allowing writes.
func DetectAndDecode(data []byte, localeHint string) Result {
	res := Result{LineEnds: CountLineEnds(data)}

	// Step 1: BOM & unmarked UTF-16 checks.
	if bytes.HasPrefix(data, bomUTF8) {
		body := data[len(bomUTF8):]
		if utf8.Valid(body) {
			return Result{Spec: Spec{Charset: CharsetUTF8, BOM: true}, Text: string(body), Writable: true, LineEnds: CountLineEnds(body)}
		}
		return Result{
			Spec:     Spec{Charset: CharsetUTF8Lossy, BOM: true},
			Text:     strings.ToValidUTF8(string(body), "\uFFFD"),
			Writable: false,
			Lossy:    true,
			LineEnds: CountLineEnds(body),
		}
	}
	if bytes.HasPrefix(data, bomUTF16LE) {
		return decodeUTF16(data[len(bomUTF16LE):], CharsetUTF16LE, true)
	}
	if bytes.HasPrefix(data, bomUTF16BE) {
		return decodeUTF16(data[len(bomUTF16BE):], CharsetUTF16BE, true)
	}
	head := data[:min(len(data), 8<<10)]
	if cs, ok := SniffUTF16WithoutBOM(head, int64(len(data))); ok {
		return decodeUTF16(data, cs, false)
	}
	if bytes.IndexByte(head, 0) >= 0 {
		res.Spec = Spec{Charset: CharsetBinary}
		res.Binary = true
		return res
	}

	// Step 2: Strict UTF-8 validation.
	if utf8.Valid(data) {
		res.Spec = Spec{Charset: CharsetUTF8}
		res.Text = string(data)
		res.Writable = true
		return res
	}

	// Step 3: Mostly-UTF-8 guard.
	if guard, _, _ := ShouldGuardMostlyUTF8(data); guard {
		return Result{
			Spec:     Spec{Charset: CharsetUTF8Lossy},
			Text:     strings.ToValidUTF8(string(data), "\uFFFD"),
			Writable: false,
			Lossy:    true,
			LineEnds: res.LineEnds,
		}
	}

	// Step 4 & 5: Locale-aware candidate selection + superset promotion.
	sample := SampleFromFirstNonASCII(data)
	for _, cs := range candidateCharsets(localeHint) {
		cs = promoteCharset(cs)
		if !sampleDecodesCleanly(sample, cs) {
			continue
		}
		// Step 6: Full-file lossless round-trip verification.
		if decoded, ok := verifyLosslessDecode(data, cs); ok {
			return Result{
				Spec:     Spec{Charset: cs},
				Text:     decoded,
				Writable: true,
				Lossy:    false,
				LineEnds: CountLineEnds([]byte(decoded)),
			}
		}
	}

	// Fallback when no candidate decodes losslessly across the full file: read-only lossy replacement.
	return Result{
		Spec:     Spec{Charset: CharsetUTF8Lossy},
		Text:     strings.ToValidUTF8(string(data), "\uFFFD"),
		Writable: false,
		Lossy:    true,
		LineEnds: res.LineEnds,
	}
}

func decodeUTF16(body []byte, cs Charset, bom bool) Result {
	enc := charsetEncoding(Spec{Charset: cs, BOM: false})
	if enc == nil {
		return Result{Spec: Spec{Charset: CharsetUTF8Lossy}, Lossy: true}
	}
	decoded, _, err := transform.Bytes(enc.NewDecoder(), body)
	if err != nil || bytes.ContainsRune(decoded, '\uFFFD') && !utf8.Valid(decoded) {
		return Result{
			Spec:     Spec{Charset: cs, BOM: bom},
			Text:     strings.ToValidUTF8(string(decoded), "\uFFFD"),
			Writable: false,
			Lossy:    true,
			LineEnds: CountLineEnds(decoded),
		}
	}
	// Verify lossless re-encoding back to UTF-16 bytes.
	reencoded, _, encErr := transform.Bytes(enc.NewEncoder(), decoded)
	if encErr != nil || !bytes.Equal(reencoded, body) {
		return Result{
			Spec:     Spec{Charset: cs, BOM: bom},
			Text:     strings.ToValidUTF8(string(decoded), "\uFFFD"),
			Writable: false,
			Lossy:    true,
			LineEnds: CountLineEnds(decoded),
		}
	}
	return Result{
		Spec:     Spec{Charset: cs, BOM: bom},
		Text:     string(decoded),
		Writable: true,
		Lossy:    false,
		LineEnds: CountLineEnds(decoded),
	}
}

func promoteCharset(cs Charset) Charset {
	// Always promote GBK/GB2312 class to GB18030 superset so 4-byte runes don't lossily fail.
	if cs == "GBK" || cs == "GB2312" {
		return CharsetGB18030
	}
	return cs
}

func candidateCharsets(localeHint string) []Charset {
	hint := strings.ToLower(strings.TrimSpace(localeHint))
	switch {
	case strings.Contains(hint, "zh-hant") || strings.Contains(hint, "zh_tw") || strings.Contains(hint, "zh-tw") || strings.Contains(hint, "zh_hk"):
		return []Charset{CharsetBig5, CharsetGB18030, CharsetShiftJIS, CharsetEUCJP, CharsetEUCKR, CharsetWin1252}
	case strings.Contains(hint, "zh"):
		return []Charset{CharsetGB18030, CharsetBig5, CharsetShiftJIS, CharsetEUCJP, CharsetEUCKR, CharsetWin1252}
	case strings.Contains(hint, "ja"):
		return []Charset{CharsetShiftJIS, CharsetEUCJP, CharsetGB18030, CharsetEUCKR, CharsetWin1252}
	case strings.Contains(hint, "ko"):
		return []Charset{CharsetEUCKR, CharsetGB18030, CharsetShiftJIS, CharsetEUCJP, CharsetWin1252}
	default:
		return []Charset{CharsetGB18030, CharsetShiftJIS, CharsetEUCKR, CharsetBig5, CharsetEUCJP, CharsetWin1252}
	}
}

func sampleDecodesCleanly(sample []byte, cs Charset) bool {
	_, ok := verifyLosslessDecode(sample, cs)
	return ok
}

func verifyLosslessDecode(raw []byte, cs Charset) (string, bool) {
	enc := charsetEncoding(Spec{Charset: cs})
	if enc == nil {
		return "", false
	}
	// If raw contains replacement bytes or fails round-trip encode -> reject.
	decoded, _, err := transform.Bytes(enc.NewDecoder(), raw)
	if err != nil {
		return "", false
	}
	if !utf8.Valid(decoded) {
		return "", false
	}
	// For non-UTF-8 inputs that themselves didn't encode U+FFFD, any U+FFFD signals decode failure.
	if bytes.ContainsRune(decoded, '\uFFFD') {
		return "", false
	}
	reencoded, _, err := transform.Bytes(enc.NewEncoder(), decoded)
	if err != nil {
		return "", false
	}
	if !bytes.Equal(reencoded, raw) {
		return "", false
	}
	return string(decoded), true
}

func charsetEncoding(spec Spec) xenc.Encoding {
	switch spec.Charset {
	case CharsetUTF8, CharsetUTF8Lossy:
		return nil
	case CharsetUTF16LE:
		policy := unicode.IgnoreBOM
		if spec.BOM {
			policy = unicode.UseBOM
		}
		return unicode.UTF16(unicode.LittleEndian, policy)
	case CharsetUTF16BE:
		policy := unicode.IgnoreBOM
		if spec.BOM {
			policy = unicode.UseBOM
		}
		return unicode.UTF16(unicode.BigEndian, policy)
	case CharsetGB18030:
		return simplifiedchinese.GB18030
	case CharsetBig5:
		return traditionalchinese.Big5
	case CharsetShiftJIS:
		return japanese.ShiftJIS
	case CharsetEUCJP:
		return japanese.EUCJP
	case CharsetEUCKR:
		return korean.EUCKR
	case CharsetWin1252:
		return charmap.Windows1252
	default:
		return nil
	}
}

// DecodeStream streams encoded bytes from r into UTF-8 written to w without
// loading the whole file in memory.
func DecodeStream(r io.Reader, w io.Writer, spec Spec) error {
	switch spec.Charset {
	case CharsetUTF8, CharsetUTF8Lossy, "":
		br := bufio.NewReaderSize(r, 64<<10)
		if spec.BOM {
			head, err := br.Peek(len(bomUTF8))
			if (err == nil || errors.Is(err, io.EOF)) && bytes.Equal(head, bomUTF8) {
				_, _ = br.Discard(len(bomUTF8))
			}
		}
		if spec.Charset == CharsetUTF8 {
			_, err := io.Copy(w, br)
			return err
		}
		// Lossy replacement stream
		buf := make([]byte, 64<<10)
		var carry []byte
		for {
			n, err := br.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				if len(carry) > 0 {
					chunk = append(carry, chunk...)
					carry = nil
				}
				validUpTo := trimTrailingIncompleteUTF8(chunk)
				if validUpTo < len(chunk) && err == nil {
					carry = append(carry[:0], chunk[validUpTo:]...)
					chunk = chunk[:validUpTo]
				}
				if _, werr := io.WriteString(w, strings.ToValidUTF8(string(chunk), "\uFFFD")); werr != nil {
					return werr
				}
			}
			if err == io.EOF {
				if len(carry) > 0 {
					_, werr := io.WriteString(w, strings.ToValidUTF8(string(carry), "\uFFFD"))
					return werr
				}
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	enc := charsetEncoding(spec)
	if enc == nil {
		return fmt.Errorf("unsupported charset %q", spec.Charset)
	}
	// When spec.BOM is true for UTF-16, skip optional BOM if present cleanly or let UseBOM handle it.
	tr := transform.NewReader(r, enc.NewDecoder())
	buf := make([]byte, 64<<10)
	_, err := io.CopyBuffer(w, tr, buf)
	return err
}

func trimTrailingIncompleteUTF8(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	limit := min(len(b), utf8.UTFMax-1)
	for back := 1; back <= limit; back++ {
		i := len(b) - back
		if utf8.RuneStart(b[i]) && !utf8.FullRune(b[i:]) {
			return i
		}
	}
	return len(b)
}

// EncodeStream streams UTF-8 text from r into target spec on w with O(1) memory,
// failing with ErrUnrepresentable instead of silently dropping characters.
func EncodeStream(r io.Reader, w io.Writer, spec Spec) error {
	if spec.Charset == CharsetUTF8Lossy {
		return errors.New("cannot overwrite in lossy read-only mode; save with explicit encoding")
	}
	if spec.Charset == "" || spec.Charset == CharsetUTF8 {
		if spec.BOM {
			if _, err := w.Write(bomUTF8); err != nil {
				return err
			}
		}
		buf := make([]byte, 64<<10)
		_, err := io.CopyBuffer(w, r, buf)
		return err
	}
	enc := charsetEncoding(spec)
	if enc == nil {
		return fmt.Errorf("unsupported target charset %q", spec.Charset)
	}
	encoder := enc.NewEncoder()
	if spec.BOM {
		switch spec.Charset {
		case CharsetUTF16LE:
			if _, err := w.Write(bomUTF16LE); err != nil {
				return err
			}
			encoder = charsetEncoding(Spec{Charset: CharsetUTF16LE, BOM: false}).NewEncoder()
		case CharsetUTF16BE:
			if _, err := w.Write(bomUTF16BE); err != nil {
				return err
			}
			encoder = charsetEncoding(Spec{Charset: CharsetUTF16BE, BOM: false}).NewEncoder()
		}
	}
	tw := transform.NewWriter(w, encoder)
	buf := make([]byte, 64<<10)
	if _, err := io.CopyBuffer(tw, r, buf); err != nil {
		return fmt.Errorf("%w: %v", ErrUnrepresentable, err)
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnrepresentable, err)
	}
	return nil
}

// ProbeFile sniffs a large file's header (first 256 KiB, or full file if smaller)
// to detect encoding without loading the entire multi-GB file into RAM.
func ProbeFile(path, localeHint string) (Spec, bool, bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Spec{}, false, false, err
	}
	f, err := os.Open(path)
	if err != nil {
		return Spec{}, false, false, err
	}
	defer f.Close()

	const probeCap = 256 << 10
	buf := make([]byte, min(fi.Size(), probeCap))
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Spec{}, false, false, err
	}
	buf = buf[:n]

	// Trim incomplete trailing UTF-8 sequence when sniffing a prefix of a larger file
	// so multi-byte characters split by probeCap don't cause false encoding errors.
	if fi.Size() > int64(probeCap) {
		if bytes.HasPrefix(buf, bomUTF8) {
			trimmed := trimTrailingIncompleteUTF8(buf[len(bomUTF8):])
			buf = buf[:len(bomUTF8)+trimmed]
		} else if !bytes.HasPrefix(buf, bomUTF16LE) && !bytes.HasPrefix(buf, bomUTF16BE) {
			if _, utf16 := SniffUTF16WithoutBOM(buf, fi.Size()); !utf16 {
				buf = buf[:trimTrailingIncompleteUTF8(buf)]
			}
		}
	}

	if cs, ok := SniffUTF16WithoutBOM(buf, fi.Size()); ok && !bytes.HasPrefix(buf, bomUTF16LE) && !bytes.HasPrefix(buf, bomUTF16BE) {
		if len(buf)%2 != 0 {
			buf = buf[:len(buf)-1]
		}
		res := decodeUTF16(buf, cs, false)
		return res.Spec, !res.Lossy, res.Binary, nil
	}

	res := DetectAndDecode(buf, localeHint)
	return res.Spec, res.Writable, res.Binary, nil
}
