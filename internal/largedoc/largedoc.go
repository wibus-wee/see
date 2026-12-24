// Package largedoc implements dual-tier document storage (in-memory vs
// disk-backed piece table), external-truncation-safe bounded range reads via
// rangeio, adaptive sparse line/byte/char checkpoint indexing, coalesced/batch
// editing, incremental log tail append, and O(1)-memory streaming transforms.
package largedoc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"sync"
	"unicode/utf8"

	"see/internal/atomicfile"
	"see/internal/encoding"
	"see/internal/rangeio"
	"see/internal/safego"
)

const (
	// DefaultSmallLimit separates full in-memory storage from disk-backed
	// range-read storage.
	DefaultSmallLimit int64 = 16 << 20
	// DefaultMaxCheckpoints caps the adaptive sparse index entry count so even
	// multi-GiB documents remain within a small constant memory budget.
	DefaultMaxCheckpoints = 8192
	// DefaultIntraLineStride sets byte stride between intra-line character
	// offset anchors for multi-MB single lines.
	DefaultIntraLineStride = 16 << 10
	// DefaultMaxSafeEditLineBytes switches extremely long single lines to
	// read-only protection rather than blocking layout/shaping.
	DefaultMaxSafeEditLineBytes = 2 << 20

	fingerprintBytes = 4 << 10
)

// ErrReadOnly reports edits attempted on a read-only document (lossy encoding
// or long-line protection).
var ErrReadOnly = errors.New("document is read-only")

// Tier distinguishes full memory documents from disk-backed piece tables.
type Tier int

const (
	TierInMemory Tier = iota
	TierDiskBacked
)

// Checkpoint maps a logical line index to byte and rune offsets in the base text.
type Checkpoint struct {
	Line       int64
	ByteOffset int64
	CharOffset int64
}

// IntraLineMark anchors character offsets inside very long single lines.
type IntraLineMark struct {
	ByteInLine int64
	CharInLine int64
}

// Options configures opening and indexing a Document.
type Options struct {
	SmallLimit           int64
	MaxCheckpoints       int
	IntraLineStride      int64
	MaxSafeEditLineBytes int64
	LocaleHint           string
	ReadOnly             bool
}

func (o *Options) normalize() {
	if o.SmallLimit <= 0 {
		o.SmallLimit = DefaultSmallLimit
	}
	if o.MaxCheckpoints <= 0 {
		o.MaxCheckpoints = DefaultMaxCheckpoints
	}
	if o.IntraLineStride <= 0 {
		o.IntraLineStride = DefaultIntraLineStride
	}
	if o.MaxSafeEditLineBytes <= 0 {
		o.MaxSafeEditLineBytes = DefaultMaxSafeEditLineBytes
	}
}

type pieceSource uint8

const (
	pieceBase pieceSource = iota
	pieceAdd
)

type piece struct {
	src pieceSource
	off int64
	len int64
}

// TextEdit represents a byte-range replacement on the logical document.
type TextEdit struct {
	Start int64
	End   int64
	Text  string
}

type docFingerprint struct {
	size   int64
	head   [sha256.Size]byte
	tail   [sha256.Size]byte
	hasRef bool
}

// Document provides a uniform line/viewport/edit interface over either
// in-memory UTF-8 text or a disk-backed range-read piece table.
type Document struct {
	mu          sync.RWMutex
	opts        Options
	tier        Tier
	path        string // path to active UTF-8 source (original or scratch mirror)
	anchorPath  string // original disk path for external modification detection
	spec        encoding.Spec
	writable    bool
	lossy       bool
	binary      bool
	longLineRO  bool
	longestLine int64
	totalLines  int64
	baseSize    int64
	baseMem     []byte
	sess        *rangeio.Session
	checkpoints []Checkpoint
	intraLine   map[int64][]IntraLineMark
	fp          docFingerprint
	pendingUTF8 []byte
	pieces      []piece
	addBuf      []byte
	mirrorTemp  string
}

// Open inspects path, detects encoding safely, chooses InMemory vs DiskBacked,
// builds bounded adaptive sparse checkpoints, and returns a unified Document.
func Open(path string, opts Options) (*Document, error) {
	opts.normalize()
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	size := fi.Size()

	d := &Document{
		opts:       opts,
		path:       path,
		anchorPath: path,
		intraLine:  map[int64][]IntraLineMark{},
	}

	if size <= opts.SmallLimit {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		res := encoding.DetectAndDecode(raw, opts.LocaleHint)
		d.tier = TierInMemory
		d.spec = res.Spec
		d.binary = res.Binary
		d.lossy = res.Lossy
		d.writable = !opts.ReadOnly && res.Writable && !res.Binary
		if !res.Binary {
			d.baseMem = []byte(res.Text)
		}
		d.baseSize = int64(len(d.baseMem))
		d.pieces = []piece{{src: pieceBase, off: 0, len: d.baseSize}}
		if err := d.indexInMemory(); err != nil {
			return nil, err
		}
		if fp, err := computeFingerprint(path, size); err == nil {
			d.fp = fp
		}
		return d, nil
	}

	// Disk-backed path: sniff head first to detect encoding without full read.
	spec, writable, binary, err := encoding.ProbeFile(path, opts.LocaleHint)
	if err != nil {
		return nil, err
	}
	d.tier = TierDiskBacked
	d.spec = spec
	d.binary = binary
	d.lossy = !writable && !binary
	d.writable = !opts.ReadOnly && writable && !binary
	if fp, err := computeFingerprint(path, size); err == nil {
		d.fp = fp
	}
	if binary {
		d.baseSize = size
		d.pieces = []piece{{src: pieceBase, off: 0, len: size}}
		return d, nil
	}

	readPath := path
	if spec.Charset != encoding.CharsetUTF8 || spec.BOM {
		mirrorPath, mErr := createDecodedMirror(path, spec)
		if mErr != nil {
			return nil, mErr
		}
		readPath = mirrorPath
		d.path = mirrorPath
		d.mirrorTemp = mirrorPath
	}

	sess, err := rangeio.Open(readPath)
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	d.sess = sess
	d.baseSize = sess.Size()
	d.pieces = []piece{{src: pieceBase, off: 0, len: d.baseSize}}
	if err := d.indexDiskParallel(); err != nil {
		_ = d.Close()
		return nil, err
	}
	if d.longestLine > opts.MaxSafeEditLineBytes {
		d.longLineRO = true
		d.writable = false
	}
	return d, nil
}

// Close releases temporary decoding mirrors owned by d.
func (d *Document) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mirrorTemp != "" {
		err := os.Remove(d.mirrorTemp)
		d.mirrorTemp = ""
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (d *Document) Tier() Tier              { d.mu.RLock(); defer d.mu.RUnlock(); return d.tier }
func (d *Document) Spec() encoding.Spec     { d.mu.RLock(); defer d.mu.RUnlock(); return d.spec }
func (d *Document) Writable() bool          { d.mu.RLock(); defer d.mu.RUnlock(); return d.writable }
func (d *Document) Lossy() bool             { d.mu.RLock(); defer d.mu.RUnlock(); return d.lossy }
func (d *Document) Binary() bool            { d.mu.RLock(); defer d.mu.RUnlock(); return d.binary }
func (d *Document) LongLineProtected() bool { d.mu.RLock(); defer d.mu.RUnlock(); return d.longLineRO }
func (d *Document) LineCount() int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return max(int64(1), d.totalLines)
}
func (d *Document) CheckpointCount() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.checkpoints)
}
func (d *Document) LongestLineBytes() int64 { d.mu.RLock(); defer d.mu.RUnlock(); return d.longestLine }
func (d *Document) PieceCount() int         { d.mu.RLock(); defer d.mu.RUnlock(); return len(d.pieces) }
func (d *Document) AnchorPath() string      { return d.anchorPath }

func (d *Document) LogicalBytes() int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var total int64
	for _, p := range d.pieces {
		total += p.len
	}
	return total
}

func computeFingerprint(path string, size int64) (docFingerprint, error) {
	f, err := os.Open(path)
	if err != nil {
		return docFingerprint{}, err
	}
	defer f.Close()
	nHead := min(size, int64(fingerprintBytes))
	buf := make([]byte, nHead)
	if _, err := io.ReadFull(f, buf); err != nil && !errors.Is(err, io.EOF) {
		return docFingerprint{}, err
	}
	headSum := sha256.Sum256(buf)
	var tailSum [sha256.Size]byte
	if size > int64(fingerprintBytes) {
		nTail := min(size, int64(fingerprintBytes))
		tbuf := make([]byte, nTail)
		if _, err := f.ReadAt(tbuf, size-nTail); err != nil && !errors.Is(err, io.EOF) {
			return docFingerprint{}, err
		}
		tailSum = sha256.Sum256(tbuf)
	} else {
		tailSum = headSum
	}
	return docFingerprint{size: size, head: headSum, tail: tailSum, hasRef: true}, nil
}

func (d *Document) indexInMemory() error {
	stride := max(int64(4<<10), d.baseSize/int64(d.opts.MaxCheckpoints))
	cps, intra, lines, longest := scanBufferChunk(d.baseMem, 0, 0, stride, d.opts.IntraLineStride)
	d.checkpoints = append([]Checkpoint{{Line: 0, ByteOffset: 0, CharOffset: 0}}, cps...)
	if len(d.checkpoints) > d.opts.MaxCheckpoints {
		d.checkpoints = downsampleCheckpoints(d.checkpoints, d.opts.MaxCheckpoints)
	}
	d.intraLine = intra
	d.totalLines = lines
	d.longestLine = longest
	if longest > d.opts.MaxSafeEditLineBytes {
		d.longLineRO = true
		d.writable = false
	}
	return nil
}

func (d *Document) indexDiskParallel() error {
	size := d.baseSize
	if size == 0 {
		d.checkpoints = []Checkpoint{{Line: 0, ByteOffset: 0, CharOffset: 0}}
		d.totalLines = 1
		return nil
	}
	workers := int(size / (32 << 20))
	maxCPU := min(runtime.NumCPU(), 8)
	if workers < 1 {
		workers = 1
	} else if workers > maxCPU {
		workers = maxCPU
	}
	if size < 4<<20 {
		workers = 1
	}
	stride := max(int64(4<<10), size/int64(d.opts.MaxCheckpoints))

	// Determine newline-aligned byte ranges for each worker so every shard starts at a clean line start.
	type span struct{ start, end int64 }
	bounds := make([]int64, workers+1)
	bounds[0] = 0
	bounds[workers] = size
	for i := 1; i < workers; i++ {
		rawOff := (size * int64(i)) / int64(workers)
		aligned, err := d.snapForwardToNewline(rawOff)
		if err != nil {
			return err
		}
		bounds[i] = aligned
	}
	var spans []span
	for i := 0; i < workers; i++ {
		if bounds[i] < bounds[i+1] {
			spans = append(spans, span{bounds[i], bounds[i+1]})
		}
	}

	type shardRes struct {
		checkpoints []Checkpoint
		intra       map[int64][]IntraLineMark
		linesBefore int64 // number of newline delimiters found inside shard
		chars       int64
		longest     int64
		err         error
	}
	results := make([]shardRes, len(spans))
	var wg sync.WaitGroup
	for i, sp := range spans {
		wg.Add(1)
		idx, sp := i, sp
		safego.Go("largedoc/index-shard", func() {
			defer wg.Done()
			res := shardRes{intra: map[int64][]IntraLineMark{}}
			const bufSize = 1 << 20
			pos := sp.start
			var lineOffset int64
			var charOffset int64
			var curLineBytes int64
			var curLineChars int64
			var lastCpByte int64 = sp.start
			for pos < sp.end {
				n := min(int64(bufSize), sp.end-pos)
				chunk, _, err := d.sess.ReadAt(context.Background(), pos, n)
				if err != nil {
					res.err = err
					results[idx] = res
					return
				}
				// Ensure we don't split a line inside CR+LF across chunk boundary.
				if len(chunk) > 0 && chunk[len(chunk)-1] == '\r' && pos+int64(len(chunk)) < sp.end {
					nextB, _, err := d.sess.ReadAt(context.Background(), pos+int64(len(chunk)), 1)
					if err == nil && len(nextB) == 1 && nextB[0] == '\n' {
						chunk = append(chunk, '\n')
					}
				}
				ascii := isASCII(chunk)
				for j := 0; j < len(chunk); {
					b := chunk[j]
					if b == '\n' || b == '\r' {
						step := 1
						if b == '\r' && j+1 < len(chunk) && chunk[j+1] == '\n' {
							step = 2
						}
						if curLineBytes > res.longest {
							res.longest = curLineBytes
						}
						lineOffset++
						res.linesBefore++
						charOffset += int64(step)
						curLineBytes = 0
						curLineChars = 0
						absByte := pos + int64(j+step)
						if absByte-lastCpByte >= stride {
							res.checkpoints = append(res.checkpoints, Checkpoint{
								Line:       lineOffset,
								ByteOffset: absByte,
								CharOffset: charOffset,
							})
							lastCpByte = absByte
						}
						j += step
						continue
					}
					var rw, rchars int64
					if ascii || b < utf8.RuneSelf {
						rw, rchars = 1, 1
					} else {
						_, w := utf8.DecodeRune(chunk[j:])
						rw, rchars = int64(w), 1
					}
					curLineBytes += rw
					curLineChars += rchars
					charOffset += rchars
					if curLineBytes > 0 && curLineBytes%d.opts.IntraLineStride == 0 {
						res.intra[lineOffset] = append(res.intra[lineOffset], IntraLineMark{
							ByteInLine: curLineBytes,
							CharInLine: curLineChars,
						})
					}
					j += int(rw)
				}
				pos += int64(len(chunk))
			}
			if curLineBytes > res.longest {
				res.longest = curLineBytes
			}
			res.chars = charOffset
			results[idx] = res
		})
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			return r.err
		}
	}

	var merged []Checkpoint
	merged = append(merged, Checkpoint{Line: 0, ByteOffset: 0, CharOffset: 0})
	var accLine int64
	var accChar int64
	var longest int64
	for _, r := range results {
		for _, cp := range r.checkpoints {
			merged = append(merged, Checkpoint{
				Line:       accLine + cp.Line,
				ByteOffset: cp.ByteOffset,
				CharOffset: accChar + cp.CharOffset,
			})
		}
		for localLine, marks := range r.intra {
			d.intraLine[accLine+localLine] = marks
		}
		if r.longest > longest {
			longest = r.longest
		}
		accLine += r.linesBefore
		accChar += r.chars
	}
	if len(merged) > d.opts.MaxCheckpoints {
		merged = downsampleCheckpoints(merged, d.opts.MaxCheckpoints)
	}
	d.checkpoints = merged
	d.totalLines = accLine + 1
	d.longestLine = longest
	return nil
}

func downsampleCheckpoints(in []Checkpoint, maxCount int) []Checkpoint {
	if len(in) <= maxCount || maxCount < 2 {
		return in
	}
	out := make([]Checkpoint, 0, maxCount)
	out = append(out, in[0])
	step := float64(len(in)-1) / float64(maxCount-1)
	for i := 1; i < maxCount-1; i++ {
		idx := int(float64(i) * step)
		if idx > 0 && idx < len(in) && out[len(out)-1].Line != in[idx].Line {
			out = append(out, in[idx])
		}
	}
	last := in[len(in)-1]
	if out[len(out)-1].Line != last.Line {
		out = append(out, last)
	}
	return out
}

func (d *Document) snapForwardToNewline(off int64) (int64, error) {
	pos := off
	for pos < d.baseSize {
		n := min(int64(8<<10), d.baseSize-pos)
		chunk, _, err := d.sess.ReadAt(context.Background(), pos, n)
		if err != nil {
			return 0, err
		}
		for i := 0; i < len(chunk); i++ {
			if chunk[i] == '\n' {
				return pos + int64(i) + 1, nil
			}
			if chunk[i] == '\r' {
				if i+1 < len(chunk) && chunk[i+1] == '\n' {
					return pos + int64(i) + 2, nil
				}
				return pos + int64(i) + 1, nil
			}
		}
		pos += int64(len(chunk))
	}
	return d.baseSize, nil
}

func scanBufferChunk(b []byte, startLine, startChar, stride, intraStride int64) ([]Checkpoint, map[int64][]IntraLineMark, int64, int64) {
	var cps []Checkpoint
	intra := map[int64][]IntraLineMark{}
	var line int64
	var charOff int64 = startChar
	var curBytes, curChars, longest int64
	var lastCpByte int64
	ascii := isASCII(b)
	for j := 0; j < len(b); {
		ch := b[j]
		if ch == '\n' || ch == '\r' {
			step := 1
			if ch == '\r' && j+1 < len(b) && b[j+1] == '\n' {
				step = 2
			}
			if curBytes > longest {
				longest = curBytes
			}
			line++
			charOff += int64(step)
			curBytes, curChars = 0, 0
			absByte := int64(j + step)
			if absByte-lastCpByte >= stride {
				cps = append(cps, Checkpoint{Line: startLine + line, ByteOffset: absByte, CharOffset: charOff})
				lastCpByte = absByte
			}
			j += step
			continue
		}
		var rw, rc int64
		if ascii || ch < utf8.RuneSelf {
			rw, rc = 1, 1
		} else {
			_, w := utf8.DecodeRune(b[j:])
			rw, rc = int64(w), 1
		}
		curBytes += rw
		curChars += rc
		charOff += rc
		if curBytes > 0 && curBytes%intraStride == 0 {
			intra[startLine+line] = append(intra[startLine+line], IntraLineMark{ByteInLine: curBytes, CharInLine: curChars})
		}
		j += int(rw)
	}
	if curBytes > longest {
		longest = curBytes
	}
	return cps, intra, line + 1, longest
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Viewport returns [startLine, startLine+count) lines with strictly bounded O(viewport) I/O.
// When an external process modifies or truncates a disk-backed file, ReadAt fails safely
// with rangeio.ErrChanged rather than triggering a SIGBUS crash.
func (d *Document) Viewport(ctx context.Context, startLine, count int64) ([]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if startLine < 0 {
		startLine = 0
	}
	if count <= 0 || d.binary {
		return nil, nil
	}
	// Find checkpoint <= startLine via binary search.
	cpIdx := sort.Search(len(d.checkpoints), func(i int) bool {
		return d.checkpoints[i].Line > startLine
	}) - 1
	if cpIdx < 0 {
		cpIdx = 0
	}
	cp := d.checkpoints[cpIdx]

	// When no edits exist (common read-only / initial view), read purely from base window.
	if len(d.pieces) == 1 && d.pieces[0].src == pieceBase && d.pieces[0].off == 0 && d.pieces[0].len == d.baseSize {
		return d.readBaseViewport(ctx, cp, startLine, count)
	}
	// Logical piece-table path: extract bounded window starting from checkpoint line.
	return d.readLogicalViewport(ctx, cp.Line, cp.ByteOffset, startLine, count)
}

func (d *Document) readBaseViewport(ctx context.Context, cp Checkpoint, startLine, count int64) ([]string, error) {
	curLine := cp.Line
	pos := cp.ByteOffset
	var out []string
	var lineBuf bytes.Buffer
	needEndLine := startLine + count
	for pos < d.baseSize && curLine < needEndLine {
		n := min(int64(64<<10), d.baseSize-pos)
		chunk, err := d.readBaseChunk(ctx, pos, int(n))
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(chunk); {
			b := chunk[i]
			if b == '\n' || b == '\r' {
				step := 1
				if b == '\r' && i+1 < len(chunk) && chunk[i+1] == '\n' {
					step = 2
				} else if b == '\r' && i+1 == len(chunk) && pos+int64(len(chunk)) < d.baseSize {
					if nextB, nerr := d.readBaseChunk(ctx, pos+int64(len(chunk)), 1); nerr == nil && len(nextB) == 1 && nextB[0] == '\n' {
						step = 2
					}
				}
				if curLine >= startLine {
					out = append(out, lineBuf.String())
				}
				lineBuf.Reset()
				curLine++
				if curLine >= needEndLine {
					return out, nil
				}
				i += step
				continue
			}
			if curLine >= startLine {
				lineBuf.WriteByte(b)
			}
			i++
		}
		pos += int64(len(chunk))
	}
	if curLine >= startLine && curLine < needEndLine && (lineBuf.Len() > 0 || curLine < d.totalLines) {
		out = append(out, lineBuf.String())
	}
	return out, nil
}

func (d *Document) isUnmodifiedBase() bool {
	return len(d.addBuf) == 0 && len(d.pieces) == 1 && d.pieces[0].src == pieceBase && d.pieces[0].off == 0 && d.pieces[0].len == d.baseSize
}

func (d *Document) readLogicalViewport(ctx context.Context, cpLine, cpByte, startLine, count int64) ([]string, error) {
	// Read only from logical offset near cpByte forward until startLine+count lines collected.
	curLine := cpLine
	if !d.isUnmodifiedBase() {
		// Fall back to byte stream starting from 0 when edits exist before checkpoint.
		cpLine = 0
		cpByte = 0
		curLine = 0
	}
	needEnd := startLine + count
	var out []string
	var lineBuf bytes.Buffer
	pendingCR := false
	err := d.streamLogicalRange(ctx, cpByte, func(chunk []byte) (bool, error) {
		for _, b := range chunk {
			if pendingCR {
				pendingCR = false
				if b == '\n' {
					continue
				}
			}
			if b == '\n' || b == '\r' {
				pendingCR = b == '\r'
				if curLine >= startLine {
					out = append(out, lineBuf.String())
				}
				lineBuf.Reset()
				curLine++
				if curLine >= needEnd {
					return false, nil
				}
				continue
			}
			if curLine >= startLine {
				lineBuf.WriteByte(b)
			}
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	if curLine >= startLine && curLine < needEnd && (lineBuf.Len() > 0 || len(out) == 0) {
		out = append(out, lineBuf.String())
	}
	return out, nil
}

func (d *Document) readBaseChunk(ctx context.Context, off int64, n int) ([]byte, error) {
	if d.tier == TierInMemory {
		end := min(off+int64(n), d.baseSize)
		if off >= end {
			return nil, nil
		}
		return d.baseMem[off:end], nil
	}
	chunk, _, err := d.sess.ReadAt(ctx, off, int64(n))
	return chunk, err
}

func (d *Document) streamLogicalRange(ctx context.Context, startLogOff int64, fn func([]byte) (bool, error)) error {
	var cur int64
	for _, p := range d.pieces {
		pEnd := cur + p.len
		if pEnd <= startLogOff {
			cur = pEnd
			continue
		}
		skip := max(int64(0), startLogOff-cur)
		rem := p.len - skip
		pos := p.off + skip
		for rem > 0 {
			step := int(min(rem, int64(64<<10)))
			var chunk []byte
			if p.src == pieceBase {
				var err error
				chunk, err = d.readBaseChunk(ctx, pos, step)
				if err != nil {
					return err
				}
			} else {
				chunk = d.addBuf[pos : pos+int64(step)]
			}
			cont, err := fn(chunk)
			if err != nil || !cont {
				return err
			}
			pos += int64(len(chunk))
			rem -= int64(len(chunk))
		}
		cur = pEnd
	}
	return nil
}

// Insert applies an insert at byte offset off, coalescing sequential tail-append
// typing into the active add piece for O(1) amortized updates.
func (d *Document) Insert(off int64, text string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.writable {
		return ErrReadOnly
	}
	if len(text) == 0 {
		return nil
	}
	d.insertLocked(off, text)
	d.recomputeLineCountFast(text, "")
	return nil
}

func (d *Document) insertLocked(off int64, text string) {
	addOff := int64(len(d.addBuf))
	d.addBuf = append(d.addBuf, text...)
	newPiece := piece{src: pieceAdd, off: addOff, len: int64(len(text))}

	var cur int64
	var out []piece
	inserted := false
	for _, p := range d.pieces {
		if !inserted && off == cur {
			// Check coalescing with previous add piece tail.
			if len(out) > 0 && out[len(out)-1].src == pieceAdd && out[len(out)-1].off+out[len(out)-1].len == addOff {
				out[len(out)-1].len += newPiece.len
			} else {
				out = append(out, newPiece)
			}
			inserted = true
		}
		if !inserted && off > cur && off < cur+p.len {
			left := off - cur
			right := p.len - left
			out = append(out, piece{src: p.src, off: p.off, len: left})
			out = append(out, newPiece)
			out = append(out, piece{src: p.src, off: p.off + left, len: right})
			inserted = true
			cur += p.len
			continue
		}
		out = append(out, p)
		cur += p.len
	}
	if !inserted {
		if len(out) > 0 && out[len(out)-1].src == pieceAdd && out[len(out)-1].off+out[len(out)-1].len == addOff {
			out[len(out)-1].len += newPiece.len
		} else {
			out = append(out, newPiece)
		}
	}
	d.pieces = out
}

func (d *Document) recomputeLineCountFast(added, removed string) {
	delta := int64(stringsCountLines(added) - stringsCountLines(removed))
	d.totalLines = max(int64(1), d.totalLines+delta)
}

func stringsCountLines(s string) int {
	st := encoding.CountLineEnds([]byte(s))
	return int(st.LF + st.CR + st.CRLF)
}

// BatchEdit applies sorted non-overlapping edits in a single O(pieces + edits)
// merge pass instead of splitting pieces repeatedly.
func (d *Document) BatchEdit(edits []TextEdit) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.writable {
		return ErrReadOnly
	}
	if len(edits) == 0 {
		return nil
	}
	sorted := make([]TextEdit, len(edits))
	copy(sorted, edits)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Start != sorted[j].Start {
			return sorted[i].Start < sorted[j].Start
		}
		return sorted[i].End < sorted[j].End
	})
	// Validate non-overlapping
	for i := 1; i < len(sorted); i++ {
		if sorted[i].Start < sorted[i-1].End {
			return fmt.Errorf("overlapping batch edit [%d,%d) and [%d,%d)", sorted[i-1].Start, sorted[i-1].End, sorted[i].Start, sorted[i].End)
		}
	}

	removedLines, err := d.countDeletedLines(context.Background(), sorted)
	if err != nil {
		return err
	}

	var nextPieces []piece
	var cursor int64
	ei := 0
	for _, p := range d.pieces {
		pStart := cursor
		pEnd := cursor + p.len
		posInPiece := int64(0)
		for ei < len(sorted) {
			ed := sorted[ei]
			if ed.Start > pEnd {
				break
			}
			// Keep untouched prefix of piece before ed.Start.
			keepStart := pStart + posInPiece
			if ed.Start > keepStart {
				keepLen := ed.Start - keepStart
				nextPieces = appendPieceMerged(nextPieces, piece{src: p.src, off: p.off + posInPiece, len: keepLen})
				posInPiece += keepLen
			}
			// Consume replacement text once if edit started inside/before this piece boundary.
			if ed.Start >= pStart+posInPiece || ed.End > pStart+posInPiece {
				if ed.Text != "" {
					addOff := int64(len(d.addBuf))
					d.addBuf = append(d.addBuf, ed.Text...)
					nextPieces = appendPieceMerged(nextPieces, piece{src: pieceAdd, off: addOff, len: int64(len(ed.Text))})
				}
			}
			if ed.End <= pEnd {
				posInPiece = ed.End - pStart
				ei++
			} else {
				// Edit spans past end of this piece; skip rest of piece and shrink edit start for next piece.
				sorted[ei].Start = pEnd
				sorted[ei].Text = "" // replacement text already emitted
				posInPiece = p.len
				break
			}
		}
		if posInPiece < p.len {
			nextPieces = appendPieceMerged(nextPieces, piece{src: p.src, off: p.off + posInPiece, len: p.len - posInPiece})
		}
		cursor = pEnd
	}
	for ; ei < len(sorted); ei++ {
		ed := sorted[ei]
		if ed.Text != "" {
			addOff := int64(len(d.addBuf))
			d.addBuf = append(d.addBuf, ed.Text...)
			nextPieces = appendPieceMerged(nextPieces, piece{src: pieceAdd, off: addOff, len: int64(len(ed.Text))})
		}
	}
	d.pieces = nextPieces
	var addedLines int64
	for _, ed := range edits {
		addedLines += int64(stringsCountLines(ed.Text))
	}
	d.totalLines = max(int64(1), d.totalLines+addedLines-removedLines)
	return nil
}

func (d *Document) countDeletedLines(ctx context.Context, sorted []TextEdit) (int64, error) {
	var removed, cursor int64
	ei, prevCR := 0, false
	for _, p := range d.pieces {
		pStart, pEnd := cursor, cursor+p.len
		for ei < len(sorted) && sorted[ei].End <= pStart {
			prevCR, ei = false, ei+1
		}
		for ei < len(sorted) && sorted[ei].Start < pEnd {
			ed := sorted[ei]
			if ed.End <= ed.Start {
				prevCR, ei = false, ei+1
				continue
			}
			ovStart, ovEnd := max(ed.Start, pStart), min(ed.End, pEnd)
			for pos, rem := p.off+(ovStart-pStart), ovEnd-ovStart; rem > 0; {
				step := int(min(rem, int64(64<<10)))
				var chunk []byte
				if p.src == pieceBase {
					var err error
					if chunk, err = d.readBaseChunk(ctx, pos, step); err != nil {
						return 0, err
					}
				} else {
					chunk = d.addBuf[pos : pos+int64(step)]
				}
				for _, b := range chunk {
					if (b == '\n' && !prevCR) || b == '\r' {
						removed++
					}
					prevCR = b == '\r'
				}
				if len(chunk) == 0 {
					break
				}
				pos, rem = pos+int64(len(chunk)), rem-int64(len(chunk))
			}
			if ed.End <= pEnd {
				prevCR, ei = false, ei+1
			} else {
				break
			}
		}
		cursor = pEnd
	}
	return removed, nil
}

func appendPieceMerged(out []piece, p piece) []piece {
	if p.len <= 0 {
		return out
	}
	if len(out) > 0 {
		last := &out[len(out)-1]
		if last.src == p.src && last.off+last.len == p.off {
			last.len += p.len
			return out
		}
	}
	return append(out, p)
}

// RefreshAppended incrementally indexes newly appended bytes of an active log
// file ONLY when both the head and old-tail fingerprints still match, buffering
// trailing incomplete UTF-8 bytes across consecutive appends.
func (d *Document) RefreshAppended() (newLines int64, ok bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tier != TierDiskBacked || d.mirrorTemp != "" || !d.fp.hasRef {
		return 0, false, nil
	}
	fi, err := os.Stat(d.path)
	if err != nil {
		return 0, false, err
	}
	newSize := fi.Size()
	if newSize < d.fp.size {
		return 0, false, nil // truncated: must conflict / reindex
	}
	if newSize == d.fp.size {
		return 0, true, nil
	}
	f, err := os.Open(d.path)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()

	// Verify old head matches.
	headN := min(d.fp.size, int64(fingerprintBytes))
	hbuf := make([]byte, headN)
	if _, err := io.ReadFull(f, hbuf); err != nil {
		return 0, false, err
	}
	if sha256.Sum256(hbuf) != d.fp.head {
		return 0, false, nil
	}
	// Verify old tail matches.
	if d.fp.size > int64(fingerprintBytes) {
		tailOff := d.fp.size - int64(fingerprintBytes)
		tbuf := make([]byte, fingerprintBytes)
		if _, err := f.ReadAt(tbuf, tailOff); err != nil {
			return 0, false, err
		}
		if sha256.Sum256(tbuf) != d.fp.tail {
			return 0, false, nil
		}
	}

	// Incremental scan over [d.fp.size, newSize), prepending any trailing partial UTF-8.
	delta := newSize - d.fp.size
	raw := make([]byte, len(d.pendingUTF8)+int(delta))
	copy(raw, d.pendingUTF8)
	if _, err := f.ReadAt(raw[len(d.pendingUTF8):], d.fp.size); err != nil && !errors.Is(err, io.EOF) {
		return 0, false, err
	}
	validEnd := trimTrailingIncompleteUTF8(raw)
	d.pendingUTF8 = append(d.pendingUTF8[:0], raw[validEnd:]...)
	complete := raw[:validEnd]
	st := encoding.CountLineEnds(complete)
	added := st.LF + st.CR + st.CRLF
	d.totalLines += added
	d.baseSize = newSize - int64(len(d.pendingUTF8))
	if len(d.pieces) == 1 && d.pieces[0].src == pieceBase {
		d.pieces[0].len = d.baseSize
	}
	if sess, serr := rangeio.Open(d.path); serr == nil {
		d.sess = sess
	}
	if newFP, ferr := computeFingerprint(d.path, newSize); ferr == nil {
		d.fp = newFP
	}
	return added, true, nil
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

// SaveTo writes the logical document back to dst (or anchorPath when empty) via
// O(1) streaming encoding verification and atomic rename replacement, checking
// that anchorPath was not concurrently altered before publishing unless overwrite is true.
func (d *Document) SaveTo(dst string, targetSpec *encoding.Spec, overwrite bool) error {
	d.mu.RLock()
	spec := d.spec
	if targetSpec != nil {
		spec = *targetSpec
	}
	writable := d.writable
	anchor := d.anchorPath
	origFP := d.fp
	tier := d.tier
	d.mu.RUnlock()

	if targetSpec == nil && !writable {
		return ErrReadOnly
	}
	if dst == "" {
		dst = anchor
	}
	if !overwrite && origFP.hasRef && dst == anchor {
		if fi, err := os.Stat(anchor); err == nil {
			curFP, fpErr := computeFingerprint(anchor, fi.Size())
			if fpErr != nil || curFP != origFP {
				return rangeio.ErrChanged
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	err := atomicfile.WriteFilePerm(dst, 0o600, func(w io.Writer) error {
		pr, pw := io.Pipe()
		errCh := make(chan error, 1)
		safego.Go("largedoc/encode", func() {
			errCh <- encoding.EncodeStream(pr, w, spec)
			_ = pr.Close()
		})
		d.mu.RLock()
		defer d.mu.RUnlock()
		writeErr := d.streamLogicalRange(context.Background(), 0, func(chunk []byte) (bool, error) {
			if _, err := pw.Write(chunk); err != nil {
				return false, err
			}
			return true, nil
		})
		_ = pw.CloseWithError(writeErr)
		encErr := <-errCh
		if encErr != nil && (writeErr == nil || errors.Is(writeErr, io.ErrClosedPipe)) {
			return encErr
		}
		return writeErr
	})
	if err != nil || dst != anchor {
		return err
	}
	fi, err := os.Stat(anchor)
	if err != nil {
		return err
	}
	newFP, err := computeFingerprint(anchor, fi.Size())
	if err != nil {
		return err
	}
	if tier == TierInMemory {
		d.mu.Lock()
		d.fp, d.spec = newFP, spec
		d.mu.Unlock()
		return nil
	}
	newReadPath, newMirror := anchor, ""
	if spec.Charset != encoding.CharsetUTF8 || spec.BOM {
		if newMirror, err = createDecodedMirror(anchor, spec); err != nil {
			return err
		}
		newReadPath = newMirror
	}
	newSess, err := rangeio.Open(newReadPath)
	if err != nil {
		if newMirror != "" {
			_ = os.Remove(newMirror)
		}
		return err
	}
	d.mu.Lock()
	oldMirror := d.mirrorTemp
	d.spec, d.fp, d.path, d.mirrorTemp, d.sess = spec, newFP, newReadPath, newMirror, newSess
	d.baseSize = newSess.Size()
	d.pieces = []piece{{src: pieceBase, off: 0, len: d.baseSize}}
	d.addBuf, d.pendingUTF8, d.checkpoints = nil, nil, nil
	d.intraLine = map[int64][]IntraLineMark{}
	idxErr := d.indexDiskParallel()
	d.mu.Unlock()
	if oldMirror != "" && oldMirror != newMirror {
		_ = os.Remove(oldMirror)
	}
	return idxErr
}
