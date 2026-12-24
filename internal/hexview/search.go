package hexview

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"see/internal/rangeio"
)

// ErrNotFound reports a search that scanned to the end of the file.
var ErrNotFound = errors.New("no match before the end of the file")

// Pattern parses a find query: hex bytes after "hex:", UTF-8 text
// otherwise.
func Pattern(query string) ([]byte, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(query), "hex:"); ok {
		compact := strings.Join(strings.Fields(rest), "")
		data, err := hex.DecodeString(compact)
		if err != nil {
			return nil, fmt.Errorf("parsing hex bytes: %w", err)
		}
		return data, nil
	}
	return []byte(query), nil
}

// Find scans the pinned version of the file for the first occurrence of
// pattern at or after start. The scan streams in order, so live memory
// stays bounded by one chunk plus the pattern no matter the file, and it
// fails with rangeio.ErrChanged rather than mixing bytes of two versions
// into one match position. An empty pattern matches at start; a negative
// start is an error, as Scan and ReadAt contract.
func Find(ctx context.Context, s *rangeio.Session, start int64, pattern []byte) (int64, error) {
	if start < 0 {
		return -1, fmt.Errorf("rangeio: negative start %d", start)
	}
	if len(pattern) == 0 {
		if start <= s.Size() {
			return start, nil
		}
		return -1, ErrNotFound
	}
	found := int64(-1)
	// Every position of the file is searched in the chunk its byte starts
	// in, and a match spanning a chunk boundary starts within the last
	// len(pattern)-1 bytes of a chunk. Reusing one overlap buffer of
	// 2*(len(pattern)-1) bytes lets us check boundary matches without
	// copying each streamed chunk, keeping heap allocations O(1) in file
	// size. The boundary slice is checked before data so the lowest match
	// offset always wins, and the scan stops at the first hit.
	keep := len(pattern) - 1
	var overlap []byte
	if keep > 0 {
		overlap = make([]byte, 2*keep)
	}
	tailLen := 0
	err := s.Scan(ctx, start, 0, func(off int64, data []byte) bool {
		if tailLen > 0 {
			head := min(len(data), keep)
			copy(overlap[tailLen:], data[:head])
			if i := bytes.Index(overlap[:tailLen+head], pattern); i >= 0 {
				found = off - int64(tailLen) + int64(i)
				return false
			}
		}
		if i := bytes.Index(data, pattern); i >= 0 {
			found = off + int64(i)
			return false
		}
		if keep > 0 {
			if len(data) >= keep {
				copy(overlap, data[len(data)-keep:])
				tailLen = keep
			} else {
				total := tailLen + len(data)
				if total > keep {
					shift := total - keep
					copy(overlap, overlap[shift:tailLen])
					tailLen -= shift
				}
				copy(overlap[tailLen:], data)
				tailLen += len(data)
			}
		}
		return true
	})
	if err != nil {
		return -1, err
	}
	if found < 0 {
		return -1, ErrNotFound
	}
	return found, nil
}
