package msharemobile

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestMobileStartStatusStop(t *testing.T) {
	bannerJSON, err := Start(t.TempDir(), `{"nickname":"测试手机","platform":"android","disable_lan":true,"disable_default_server":true}`)
	if err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer func() { _ = Stop() }()

	if !IsRunning() {
		t.Fatalf("Start 后 IsRunning 应为 true")
	}

	var b struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(bannerJSON), &b); err != nil || b.Port == 0 || b.Token == "" {
		t.Fatalf("握手 JSON 无效: %s", bannerJSON)
	}

	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/local/v1/status", b.Port), nil)
	req.Header.Set("Authorization", "Bearer "+b.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("调用 /local/v1/status 失败: status=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	if err := Stop(); err != nil {
		t.Fatalf("Stop 失败: %v", err)
	}
	if IsRunning() {
		t.Fatalf("Stop 后 IsRunning 应为 false")
	}
}
