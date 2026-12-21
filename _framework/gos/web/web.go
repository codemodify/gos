package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gos-build/gos/stop"
)

// Result is the answer to a web request. Err is set when there was no answer,
// and when the server answered with an error: StatusCode is 0 without one.
type Result struct {
	Body       string
	StatusCode int
	Err        error
}

// HTTP has short calls for web requests. Get and Post give up
// after a minute, and stop the script on a failure, also when the server answers with an
// error. Use Go's net/http for anything more.
type HTTP interface {
	// Get returns what the server sends for url.
	Get(url string) string
	// GetCatchErr is Get, but lets the script handle a failure.
	GetCatchErr(url string) Result
	// Post sends body and returns the answer.
	Post(url string, contentType string, body string) string
	// PostCatchErr is Post, but lets the script handle a failure.
	PostCatchErr(url string, contentType string, body string) Result
	// Download writes what the server sends to a file, without keeping it in
	// memory, and returns its .SHA256, .SHA512 and .Size. It may take as long as
	// it needs, but gives up after a minute without any data.
	Download(url string, path string) Download
	// DownloadCatchErr is Download, but lets the script handle a failure: .Err
	// and .StatusCode.
	DownloadCatchErr(url string, path string) Download
}

type web struct {
	client *http.Client
}

func NewHTTP() HTTP {
	return &web{&http.Client{Timeout: time.Minute}}
}

func (thisRef *web) Get(url string) string {
	return bodyOrStop(thisRef.GetCatchErr(url))
}

func (thisRef *web) GetCatchErr(url string) Result {
	return read(thisRef.client.Get(url))
}

func (thisRef *web) Post(url string, contentType string, body string) string {
	return bodyOrStop(thisRef.PostCatchErr(url, contentType, body))
}

func (thisRef *web) PostCatchErr(url string, contentType string, body string) Result {
	return read(thisRef.client.Post(url, contentType, strings.NewReader(body)))
}

func bodyOrStop(result Result) string {
	if result.Err != nil {
		stop.Script(1, strings.TrimSpace(result.Err.Error()+"\n"+result.Body))
	}
	return result.Body
}

func read(response *http.Response, err error) Result {
	if err != nil {
		return Result{Err: err}
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	request := response.Request
	if err == nil && response.StatusCode >= 400 {
		err = fmt.Errorf("%s %s: %s", request.Method, request.URL.Redacted(), response.Status)
	}
	return Result{Body: string(body), StatusCode: response.StatusCode, Err: err}
}
