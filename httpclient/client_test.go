package httpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientsReachLocalServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test") != "1" {
			t.Errorf("缺少请求头，客户端可能没转发")
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	for _, name := range []string{ClientNetHTTP, ClientTLS, ClientReq} {
		result, err := Do(context.Background(), Call{
			URL:     server.URL,
			Client:  name,
			Header:  map[string]string{"X-Test": "1"},
			Timeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("%s 请求失败：%v", name, err)
		}
		if result.StatusCode != http.StatusCreated || string(result.Body) != "ok" {
			t.Fatalf("%s 响应是 %d %q", name, result.StatusCode, result.Body)
		}
	}
}

func TestUnknownClient(t *testing.T) {
	_, err := Do(context.Background(), Call{URL: "http://127.0.0.1", Client: "httpx"})
	if err == nil {
		t.Fatal("未知客户端应失败")
	}
}

func TestRotationSkipsFailure(t *testing.T) {
	original := send
	t.Cleanup(func() { send = original })
	calls := 0
	send = func(ctx context.Context, call Call) (*Result, error) {
		calls++
		if call.Proxy == "http://1.2.3.4:1" {
			return nil, context.DeadlineExceeded
		}
		if call.Proxy == "http://5.6.7.8:2" {
			return &Result{StatusCode: http.StatusServiceUnavailable}, nil
		}
		return &Result{StatusCode: http.StatusOK, Body: []byte("ok")}, nil
	}
	rotator, err := NewRotator([]string{"http://1.2.3.4:1", "http://5.6.7.8:2", "http://9.9.9.9:3"}, "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := DoRotating(context.Background(), Call{URL: "https://example.com"}, rotator, 0)
	if err != nil {
		t.Fatal(err)
	}
	if result.StatusCode != http.StatusOK || calls != 3 {
		t.Fatalf("状态 %d，调用 %d 次", result.StatusCode, calls)
	}
}
