package v2

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/model"
	"github.com/ElaineRosa6/unimap-v2/internal/verifier"
	"github.com/gorilla/mux"
)

type stubAssetVerifier struct {
	called bool
}

func (s *stubAssetVerifier) VerifyBatch(_ context.Context, assets []*model.Asset) []*model.Asset {
	s.called = true
	for i, asset := range assets {
		status := "open"
		confidence := 0.95
		if i == 1 {
			status = "closed"
			confidence = 0.9
		}
		asset.Verification = &model.Verification{
			Status:         status,
			Confidence:     confidence,
			ResponseTimeMs: int64(i + 2),
			Service:        "http",
			Version:        "1.1",
			VerifiedAt:     time.Unix(123, 0).UTC(),
		}
	}
	return assets
}

func TestHandleVerifyUsesPortVerifierResults(t *testing.T) {
	stub := &stubAssetVerifier{}
	handler := NewHandler(nil, nil)
	handler.SetVerifier(stub)
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v2/verify", strings.NewReader(`{"assets":[{"ip":"93.184.216.34","port":80},{"ip":"93.184.216.35","port":81}]}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !stub.called {
		t.Fatal("expected verifier to be called")
	}

	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Results []VerifyResultResponse `json:"results"`
			Total   int                    `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Success || response.Data.Total != 2 || len(response.Data.Results) != 2 {
		t.Fatalf("unexpected response: %+v", response)
	}
	if !response.Data.Results[0].Verified || response.Data.Results[0].Status != "open" {
		t.Fatalf("unexpected open result: %+v", response.Data.Results[0])
	}
	if response.Data.Results[1].Verified || response.Data.Results[1].Status != "closed" {
		t.Fatalf("unexpected closed result: %+v", response.Data.Results[1])
	}
}

func TestHandleVerifyRejectsInvalidAsset(t *testing.T) {
	stub := &stubAssetVerifier{}
	handler := NewHandler(nil, nil)
	handler.SetVerifier(stub)
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v2/verify", strings.NewReader(`{"assets":[{"ip":"not-an-ip","port":70000}]}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if stub.called {
		t.Fatal("verifier should not be called for invalid input")
	}
}

func TestHandleVerifyWithRealLoopbackPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on loopback: %v", err)
	}
	defer listener.Close()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		buffer := make([]byte, 1024)
		_, _ = conn.Read(buffer)
		_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"))
	}()

	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split listener address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse listener port: %v", err)
	}

	handler := NewHandler(nil, nil)
	handler.SetVerifier(verifier.NewPortVerifier(verifier.WithAllowPrivateIP(true)))
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)
	body := `{"assets":[{"ip":"127.0.0.1","port":` + strconv.Itoa(port) + `}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v2/verify", strings.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	<-serverDone

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Data struct {
			Results []VerifyResultResponse `json:"results"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Data.Results) != 1 || !response.Data.Results[0].Verified || response.Data.Results[0].Service != "http" {
		t.Fatalf("unexpected real verification result: %+v", response.Data.Results)
	}
}

func TestHandleVerifyRejectsPrivateAndMetadataIPs(t *testing.T) {
	stub := &stubAssetVerifier{}
	handler := NewHandler(nil, nil)
	handler.SetVerifier(stub)
	router := mux.NewRouter()
	handler.RegisterRoutes(router, nil)

	for _, ip := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v2/verify", strings.NewReader(`{"assets":[{"ip":"`+ip+`","port":80}]}`))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for private IP %s, got %d: %s", ip, rec.Code, rec.Body.String())
		}
	}
	if stub.called {
		t.Fatal("verifier should not be called for private/restricted IPs")
	}
}
