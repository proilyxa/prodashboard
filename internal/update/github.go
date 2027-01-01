package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"time"
)

const (
	Repo          = "proilyxa/prodashboard"
	checksumsFile = "checksums.txt"
	maxBinary     = 200 << 20
	maxMeta       = 1 << 20
)

var webBase = "https://github.com"

type Release struct {
	Version string `json:"version"`
	URL     string `json:"url"`
}

type source struct {
	latestPage, downloads string
	client                *http.Client
}

func github() source {
	return source{
		latestPage: webBase + "/" + Repo + "/releases/latest",
		downloads:  webBase + "/" + Repo + "/releases/download/",
		client: &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return errors.New("refusing a redirect to an unencrypted address")
			}
			if len(via) > 5 {
				return errors.New("too many redirects")
			}
			return nil
		}},
	}
}

func assetName() string { return "prodashboard-" + runtime.GOOS + "-" + runtime.GOARCH + exeSuffix }

func (s source) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "prodashboard")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil, errors.New("not found on GitHub")
		}
		return nil, fmt.Errorf("GitHub answered %s", res.Status)
	}
	return res, nil
}

// The page redirects to the latest release. The API would answer too, but only 60 times an hour for
// everyone behind the same address, which a VPN or a provider often shares.
func (s source) latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.latestPage, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("User-Agent", "prodashboard")
	client := http.Client{
		Transport:     s.client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	res.Body.Close()
	to, err := res.Location()
	if err != nil {
		return Release{}, fmt.Errorf("GitHub answered %s", res.Status)
	}
	tag := path.Base(to.Path)
	if !IsRelease(tag) {
		return Release{}, errors.New("no release found on GitHub")
	}
	return Release{Version: tag, URL: webBase + "/" + Repo + "/releases/tag/" + tag}, nil
}

func (s source) checksum(ctx context.Context, version, asset string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := s.get(ctx, s.downloads+version+"/"+checksumsFile)
	if err != nil {
		return "", fmt.Errorf("checksums: %w", err)
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(res.Body, maxMeta))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset {
			return strings.ToLower(f[0]), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("the release has no %s", asset)
}

type counter struct {
	done, total int64
	report      func(done, total int64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	c.report(c.done, c.total)
	return len(p), nil
}

func (s source) download(ctx context.Context, version, dst string, report func(done, total int64)) error {
	want, err := s.checksum(ctx, version, assetName())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	res, err := s.get(ctx, s.downloads+version+"/"+assetName())
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_ = os.Remove(dst)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum, &counter{total: max(res.ContentLength, 0), report: report}), io.LimitReader(res.Body, maxBinary+1))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
	case n > maxBinary:
		err = errors.New("the file is too large")
	case hex.EncodeToString(sum.Sum(nil)) != want:
		err = errors.New("checksum mismatch, the file was not installed")
	}
	if err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("download %s: %w", version, err)
	}
	return nil
}
