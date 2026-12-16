package translate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winHTTP         = windows.NewLazySystemDLL("winhttp.dll")
	openSession     = winHTTP.NewProc("WinHttpOpen")
	setTimeouts     = winHTTP.NewProc("WinHttpSetTimeouts")
	connectServer   = winHTTP.NewProc("WinHttpConnect")
	openRequest     = winHTTP.NewProc("WinHttpOpenRequest")
	sendRequest     = winHTTP.NewProc("WinHttpSendRequest")
	receiveResponse = winHTTP.NewProc("WinHttpReceiveResponse")
	queryHeaders    = winHTTP.NewProc("WinHttpQueryHeaders")
	readData        = winHTTP.NewProc("WinHttpReadData")
	closeHandle     = winHTTP.NewProc("WinHttpCloseHandle")
)

// Use the Windows HTTP stack for the built-in Google service. Custom endpoints
// and explicit environment proxies keep the regular Go transport.
func googleHTTPClient() *http.Client {
	return &http.Client{Timeout: 8 * time.Second, Transport: googleTransport{}}
}

type googleTransport struct{}

func (googleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := http.ProxyFromEnvironment(req)
	u := req.URL
	if err != nil || proxy != nil || req.Method != http.MethodGet || u.Scheme+"://"+u.Host+u.Path != defaultGoogleGTXEndpoint {
		return SharedTransport().RoundTrip(req)
	}
	ctx := req.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// WinHTTP synchronous handles must be closed by their owner. A canceled
	// search can return immediately while the bounded native call unwinds.
	type result struct {
		status int
		body   []byte
		err    error
	}
	done := make(chan result, 1)
	host, path := u.Hostname(), u.RequestURI()
	go func() {
		status, body, err := googleGET(ctx, host, path)
		done <- result{status, body, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		if r.err != nil {
			return nil, r.err
		}
		return &http.Response{
			Request:    req,
			StatusCode: r.status,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewReader(r.body)),
		}, nil
	}
}

func googleGET(ctx context.Context, hostname, path string) (int, []byte, error) {
	const (
		automaticProxy = 4
		secure         = 0x00800000
		numericStatus  = 19 | 0x20000000
	)
	session, _, err := openSession.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("FluentLauncher"))), automaticProxy, 0, 0, 0)
	if session == 0 {
		return 0, nil, err
	}
	defer closeHandle.Call(session)
	timeout := 8 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline))
	}
	ms := uintptr(max(1, timeout.Milliseconds()))
	if ok, _, err := setTimeouts.Call(session, ms, ms, ms, ms); ok == 0 {
		return 0, nil, err
	}
	host := windows.StringToUTF16Ptr(hostname)
	server, _, err := connectServer.Call(session, uintptr(unsafe.Pointer(host)), 443, 0)
	if server == 0 {
		return 0, nil, err
	}
	defer closeHandle.Call(server)
	request, _, err := openRequest.Call(server, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(path))), 0, 0, 0, secure)
	if request == 0 {
		return 0, nil, err
	}
	defer closeHandle.Call(request)
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	if ok, _, err := sendRequest.Call(request, 0, 0, 0, 0, 0, 0); ok == 0 {
		return 0, nil, err
	}
	if ok, _, err := receiveResponse.Call(request, 0); ok == 0 {
		return 0, nil, err
	}
	var status uint32
	size := uint32(unsafe.Sizeof(status))
	if ok, _, err := queryHeaders.Call(request, numericStatus, 0, uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&size)), 0); ok == 0 {
		return 0, nil, err
	}
	if status != http.StatusOK {
		return int(status), nil, nil
	}
	var body bytes.Buffer
	buf := make([]byte, 16<<10)
	for {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		var n uint32
		if ok, _, err := readData.Call(request, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n))); ok == 0 {
			return 0, nil, err
		}
		if n == 0 {
			return int(status), body.Bytes(), nil
		}
		if body.Len()+int(n) > 1<<20 {
			return 0, nil, errors.New("Google 翻译响应过大")
		}
		body.Write(buf[:n])
	}
}
