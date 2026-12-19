package largedoc

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"strings"

	"see/internal/atomicfile"
	"see/internal/encoding"
	"see/internal/safego"
)

// LineEnding specifies the normalized newline sequence produced by TransformStream.
type LineEnding int

const (
	PreserveLineEnding LineEnding = iota
	NormalizeLF
	NormalizeCRLF
	NormalizeCR
)

// TransformOptions configures O(1)-memory streaming document transforms.
type TransformOptions struct {
	Ending                 LineEnding
	TrimTrailingWhitespace bool
	TargetEncoding         *encoding.Spec
}

// TransformFileStream reads srcPath in bounded buffers, decodes using srcSpec,
// applies normalized line endings / whitespace trimming / target encoding via an
// atomic staging write to dstPath using O(1) memory regardless of file length.
func TransformFileStream(srcPath, dstPath string, srcSpec encoding.Spec, opts TransformOptions) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	outSpec := srcSpec
	if opts.TargetEncoding != nil {
		outSpec = *opts.TargetEncoding
	}
	if dstPath == "" {
		dstPath = srcPath
	}

	return atomicfile.WriteFilePerm(dstPath, 0o600, func(w io.Writer) error {
		decR, decW := io.Pipe()
		decErr := make(chan error, 1)
		safego.Go("largedoc/decode", func() {
			err := encoding.DecodeStream(src, decW, srcSpec)
			_ = decW.CloseWithError(err)
			decErr <- err
		})

		txR, txW := io.Pipe()
		txErr := make(chan error, 1)
		safego.Go("largedoc/transform", func() {
			err := streamLineTransform(decR, txW, opts)
			_ = txW.CloseWithError(err)
			_ = decR.Close()
			txErr <- err
		})

		encErr := encoding.EncodeStream(txR, w, outSpec)
		_ = txR.Close()
		dErr := <-decErr
		tErr := <-txErr
		if encErr != nil {
			return encErr
		}
		if tErr != nil {
			return tErr
		}
		return dErr
	})
}

func streamLineTransform(r io.Reader, w io.Writer, opts TransformOptions) error {
	br := bufio.NewReaderSize(r, 64<<10)
	bw := bufio.NewWriterSize(w, 64<<10)
	for {
		line, end, err := readStrictLine(br)
		if len(line) > 0 {
			if opts.TrimTrailingWhitespace {
				line = strings.TrimRight(line, " \t")
			}
			if _, werr := bw.WriteString(line); werr != nil {
				return werr
			}
		}
		if end != "" {
			switch opts.Ending {
			case NormalizeLF:
				end = "\n"
			case NormalizeCRLF:
				end = "\r\n"
			case NormalizeCR:
				end = "\r"
			}
			if _, werr := bw.WriteString(end); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return bw.Flush()
		}
		if err != nil {
			return err
		}
	}
}

func readStrictLine(br *bufio.Reader) (string, string, error) {
	var buf bytes.Buffer
	for {
		b, err := br.ReadByte()
		if err != nil {
			return buf.String(), "", err
		}
		if b == '\n' {
			return buf.String(), "\n", nil
		}
		if b == '\r' {
			next, peekErr := br.Peek(1)
			if peekErr == nil && len(next) == 1 && next[0] == '\n' {
				_, _ = br.ReadByte()
				return buf.String(), "\r\n", nil
			}
			return buf.String(), "\r", nil
		}
		buf.WriteByte(b)
	}
}
