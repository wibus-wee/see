package wakatime

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
	"see/internal/datadir"
)

// downloadClient answers through the proxy of the system's settings, as
// heartbeats do: a machine that reaches GitHub only through a proxy can
// otherwise never install the CLI.
var downloadClient = &http.Client{Timeout: 2 * time.Minute, Transport: netproxy.Transport()}

// CLIMissing checks the pinned executable without installing it or creating
// the cache directory. An inaccessible cache does not establish absence.
func CLIMissing() bool {
	dst, err := cliPath()
	if err != nil {
		return false
	}
	_, err = os.Lstat(dst)
	return os.IsNotExist(err)
}

func cliPath() (string, error) {
	r, err := datadir.Resolve()
	if err != nil {
		return "", err
	}
	if r.Cache == "" || !filepath.IsAbs(r.Cache) {
		return "", errors.New("expected absolute cache directory")
	}
	name := "wakatime-cli-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(r.WakaTimeDir(), version, name), nil
}

func install(ctx context.Context) (string, error) {
	dst, err := cliPath()
	if err != nil {
		return "", err
	}
	asset := strings.TrimSuffix(filepath.Base(dst), ".exe") + ".zip"
	digest, ok := digests[asset]
	if !ok {
		return "", errors.New("unsupported WakaTime platform")
	}
	dir := filepath.Dir(dst)
	if st, err := os.Lstat(dst); err == nil && st.Mode().IsRegular() {
		return dst, nil
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	url := "https://github.com/wakatime/wakatime-cli/releases/download/" + version + "/" + asset
	return dst, downloadCLI(ctx, url, digest, dst)
}

func downloadCLI(ctx context.Context, url, digest, dst string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("WakaTime download: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (64<<20)+1))
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return errors.New("WakaTime archive checksum mismatch")
	}
	return extract(data, dst)
}
func extract(data []byte, dst string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if f.Name != filepath.Base(dst) || !f.Mode().IsRegular() || f.UncompressedSize64 > 128<<20 {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		tmp, err := os.CreateTemp(filepath.Dir(dst), ".install-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, err = io.Copy(tmp, r)
		if err == nil {
			err = tmp.Chmod(0700)
		}
		ce := tmp.Close()
		if err != nil {
			return err
		}
		if ce != nil {
			return ce
		}
		return os.Rename(tmp.Name(), dst)
	}
	return errors.New("missing WakaTime executable in archive")
}
