package httpclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tlsclient "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	"github.com/imroc/req/v3"
)

const (
	// ClientNetHTTP 是标准库客户端，不模拟浏览器指纹。
	ClientNetHTTP = "nethttp"
	// ClientTLS 使用 bogdanfinn/tls-client。默认指纹取该库里最新的 Chrome 档，不使用它自带的更旧默认档。
	ClientTLS = "tlsclient"
	// ClientReq 使用 imroc/req/v3 的 ImpersonateChrome。该库到 v3.61.0 仍固定为 Chrome 120。
	ClientReq = "req"
)

// Call 是一次 HTTP 调用。Client 取 nethttp、tlsclient 或 req。
type Call struct {
	Method  string
	URL     string
	Header  map[string]string
	Body    []byte
	Client  string
	Proxy   string
	Timeout time.Duration
}

// Result 是三种客户端共用的响应，调用方不用关心底层类型。
type Result struct {
	StatusCode int
	URL        string
	Header     http.Header
	Body       []byte
}

// send 是实际发请求的函数。测试可以替换它，避免轮换测试依赖外部代理。
var send = do

// Do 用指定客户端发请求。Proxy 为空时直连。Timeout 为空时 30 秒。
func Do(ctx context.Context, call Call) (*Result, error) {
	return send(ctx, call)
}

func do(ctx context.Context, call Call) (*Result, error) {
	if call.URL == "" {
		return nil, fmt.Errorf("请求地址不能为空")
	}
	if call.Method == "" {
		call.Method = http.MethodGet
	}
	if call.Timeout <= 0 {
		call.Timeout = 30 * time.Second
	}
	if ctx == nil {
		ctx = context.Background()
	}
	switch call.Client {
	case "", ClientNetHTTP:
		return doNetHTTP(ctx, call)
	case ClientTLS:
		return doTLSClient(ctx, call)
	case ClientReq:
		return doReq(ctx, call)
	default:
		return nil, fmt.Errorf("不支持的请求库：%s", call.Client)
	}
}

// DoRotating 按轮换换代理。传输错误、429 和 5xx 换下一个，其他状态直接返回。
// attempts 小于 1 时，每个代理最多尝试一次。
func DoRotating(ctx context.Context, call Call, rotator *Rotator, attempts int) (*Result, error) {
	if rotator == nil || rotator.Len() == 0 {
		return nil, fmt.Errorf("没有可用代理")
	}
	if attempts < 1 {
		attempts = rotator.Len()
	}
	seen := map[string]struct{}{}
	var failures []error
	spins := 0
	for len(seen) < attempts {
		spins++
		if spins > attempts*3 {
			break
		}
		choice, err := rotator.Next("")
		if err != nil {
			return nil, err
		}
		if _, ok := seen[choice.ID]; ok {
			continue
		}
		seen[choice.ID] = struct{}{}
		call.Proxy = choice.URL
		started := time.Now()
		result, err := send(ctx, call)
		elapsed := time.Since(started)
		if err != nil {
			_ = rotator.Report(choice.ID, false, elapsed)
			failures = append(failures, fmt.Errorf("%s: %w", choice.URL, err))
			continue
		}
		if retryStatus(result.StatusCode) {
			_ = rotator.Report(choice.ID, false, elapsed)
			failures = append(failures, fmt.Errorf("%s: HTTP %d", choice.URL, result.StatusCode))
			continue
		}
		_ = rotator.Report(choice.ID, true, elapsed)
		return result, nil
	}
	return nil, fmt.Errorf("代理轮换 %d 次后仍失败：%v", len(failures), failures)
}

func retryStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func doNetHTTP(ctx context.Context, call Call) (*Result, error) {
	request, err := http.NewRequestWithContext(ctx, call.Method, call.URL, bytes.NewReader(call.Body))
	if err != nil {
		return nil, err
	}
	for key, value := range call.Header {
		request.Header.Set(key, value)
	}
	client := &http.Client{Timeout: call.Timeout}
	if call.Proxy != "" {
		proxyURL, err := url.Parse(call.Proxy)
		if err != nil {
			return nil, err
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(proxyURL)
		client.Transport = transport
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	finalURL := ""
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	return &Result{StatusCode: response.StatusCode, URL: finalURL, Header: response.Header.Clone(), Body: body}, nil
}

func doTLSClient(ctx context.Context, call Call) (*Result, error) {
	options := []tlsclient.HttpClientOption{
		tlsclient.WithTimeoutMilliseconds(int(call.Timeout / time.Millisecond)),
		tlsclient.WithClientProfile(profiles.Chrome_154),
		tlsclient.WithNotFollowRedirects(),
	}
	if call.Proxy != "" {
		options = append(options, tlsclient.WithProxyUrl(call.Proxy))
	}
	client, err := tlsclient.NewHttpClient(tlsclient.NewNoopLogger(), options...)
	if err != nil {
		return nil, err
	}
	request, err := fhttp.NewRequestWithContext(ctx, call.Method, call.URL, bytes.NewReader(call.Body))
	if err != nil {
		return nil, err
	}
	for key, value := range call.Header {
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	finalURL := ""
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	header := make(http.Header, len(response.Header))
	for key, values := range response.Header {
		header[key] = append([]string(nil), values...)
	}
	return &Result{StatusCode: response.StatusCode, URL: finalURL, Header: header, Body: body}, nil
}

func doReq(ctx context.Context, call Call) (*Result, error) {
	client := req.C().ImpersonateChrome().SetTimeout(call.Timeout)
	if call.Proxy != "" {
		client.SetProxyURL(call.Proxy)
	}
	request := client.R().SetContext(ctx)
	for key, value := range call.Header {
		request.SetHeader(key, value)
	}
	if len(call.Body) > 0 {
		request.SetBody(call.Body)
	}
	response, err := request.Send(call.Method, call.URL)
	if err != nil {
		return nil, err
	}
	finalURL := ""
	if response.Response != nil && response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	header := http.Header{}
	if response.Response != nil {
		header = response.Header.Clone()
	}
	return &Result{StatusCode: response.GetStatusCode(), URL: finalURL, Header: header, Body: response.Bytes()}, nil
}
