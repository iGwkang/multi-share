package localrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/multi-share/multi-share/internal/core"
)

func TestLocalRPCSecurityAndSettings(t *testing.T) {
	eng, err := core.New(core.Options{
		DataDir:    t.TempDir(),
		Nickname:   "初始昵称",
		DisableLAN: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	srv, err := Start(eng, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	hs := srv.Handshake()
	base := fmt.Sprintf("http://127.0.0.1:%d", hs.Port)

	// 未携带 Token 应返回 401
	r1, err := http.Get(base + "/local/v1/status")
	if err != nil || r1.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未授权请求应返回 401: %v %v", r1, err)
	}
	_ = r1.Body.Close()

	// 非法 Origin 应返回 403
	reqBad, _ := http.NewRequest("GET", base+"/local/v1/status", nil)
	reqBad.Header.Set("Authorization", "Bearer "+hs.Token)
	reqBad.Header.Set("Origin", "https://attacker.example")
	r2, err := http.DefaultClient.Do(reqBad)
	if err != nil || r2.StatusCode != http.StatusForbidden {
		t.Fatalf("非法 Origin 应返回 403: %v %v", r2, err)
	}
	_ = r2.Body.Close()

	// 更新昵称
	reqPatch, _ := http.NewRequest("PATCH", base+"/local/v1/settings", bytes.NewBufferString(`{"nickname":"新设备名"}`))
	reqPatch.Header.Set("Authorization", "Bearer "+hs.Token)
	reqPatch.Header.Set("Content-Type", "application/json")
	r3, err := http.DefaultClient.Do(reqPatch)
	if err != nil || r3.StatusCode != http.StatusOK {
		t.Fatalf("更新昵称失败: %v %v", r3, err)
	}
	var out struct {
		Nickname string `json:"nickname"`
	}
	_ = json.NewDecoder(r3.Body).Decode(&out)
	_ = r3.Body.Close()
	if out.Nickname != "新设备名" {
		t.Fatalf("期望新设备名，实际: %s", out.Nickname)
	}
}
