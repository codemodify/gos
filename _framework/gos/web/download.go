package web

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"gos-build/gos/stop"
)

// stalledAfter is how long a download may go without any data.
const stalledAfter = time.Minute

// Download is a downloaded file. Err is set when there is none: StatusCode is
// 0 then when the server didn't answer.
type Download struct {
	Path       string
	Size       int64
	SHA256     string // as sha256sum shows it
	SHA512     string
	StatusCode int
	Err        error
}

func (thisRef *web) Download(url string, path string) Download {
	result := thisRef.DownloadCatchErr(url, path)
	stop.IfErr(result.Err)
	return result
}

func (thisRef *web) DownloadCatchErr(url string, path string) Download {
	result := Download{Path: path}
	result.Err = result.fetch(url)
	return result
}

func (thisRef *Download) fetch(url string) error {
	errStalled := fmt.Errorf("GET %s: no data for %s", url, stalledAfter)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	// not a limit on the whole download: a big file takes what it takes
	stalled := time.AfterFunc(stalledAfter, func() { cancel(errStalled) })
	defer stalled.Stop()
	explain := func(err error) error {
		if err != nil && errors.Is(context.Cause(ctx), errStalled) {
			return errStalled
		}
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return explain(err)
	}
	defer response.Body.Close()
	thisRef.StatusCode = response.StatusCode
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", response.Request.URL.Redacted(), response.Status)
	}

	// next to its final place first: path never has half a file
	file, err := os.CreateTemp(filepath.Dir(thisRef.Path), "."+filepath.Base(thisRef.Path)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	sum256, sum512 := sha256.New(), sha512.New()
	body := readerFunc(func(data []byte) (int, error) {
		n, err := response.Body.Read(data)
		stalled.Reset(stalledAfter)
		return n, err
	})
	thisRef.Size, err = io.Copy(io.MultiWriter(file, sum256, sum512), body)
	if err = errors.Join(explain(err), file.Close()); err != nil {
		return err
	}
	if err := os.Chmod(file.Name(), 0644); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), thisRef.Path); err != nil {
		return err
	}
	thisRef.SHA256 = hex.EncodeToString(sum256.Sum(nil))
	thisRef.SHA512 = hex.EncodeToString(sum512.Sum(nil))
	return nil
}

type readerFunc func(data []byte) (int, error)

func (thisRef readerFunc) Read(data []byte) (int, error) { return thisRef(data) }
