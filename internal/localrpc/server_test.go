package localrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/iGwkang/multi-share/internal/core"
	"github.com/iGwkang/multi-share/internal/storage/clientdb"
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

	// GET /local/v1/lan/peers
	reqLan, _ := http.NewRequest("GET", base+"/local/v1/lan/peers", nil)
	reqLan.Header.Set("Authorization", "Bearer "+hs.Token)
	rLan, err := http.DefaultClient.Do(reqLan)
	if err != nil || rLan.StatusCode != http.StatusOK {
		t.Fatalf("查询 LAN 设备失败: %v %v", rLan, err)
	}
	_ = rLan.Body.Close()

	// PATCH /local/v1/transfers（取消已有暂停任务 + 拒绝非法 action）
	nowMs := time.Now().UnixMilli()
	_ = eng.DB().SaveTransferTask(context.Background(), &clientdb.TransferTaskRecord{
		TaskID:    "task-test-1",
		Direction: "download",
		ShareID:   "share-test-1",
		Title:     "demo.bin",
		SavePath:  t.TempDir() + "/demo.bin",
		Status:    "paused",
		CreatedAt: nowMs,
		UpdatedAt: nowMs,
	})
	reqCancel, _ := http.NewRequest("PATCH", base+"/local/v1/transfers", bytes.NewBufferString(`{"task_id":"task-test-1","action":"cancel"}`))
	reqCancel.Header.Set("Authorization", "Bearer "+hs.Token)
	reqCancel.Header.Set("Content-Type", "application/json")
	rCancel, err := http.DefaultClient.Do(reqCancel)
	if err != nil || rCancel.StatusCode != http.StatusOK {
		t.Fatalf("取消传输任务失败: %v %v", rCancel, err)
	}
	_ = rCancel.Body.Close()
	gotTask, _ := eng.DB().GetTransferTask(context.Background(), "task-test-1")
	if gotTask == nil || gotTask.Status != "cancelled" {
		t.Fatalf("期望任务状态为 cancelled，实际: %+v", gotTask)
	}

	reqBadAct, _ := http.NewRequest("PATCH", base+"/local/v1/transfers", bytes.NewBufferString(`{"task_id":"task-test-1","action":"invalid"}`))
	reqBadAct.Header.Set("Authorization", "Bearer "+hs.Token)
	reqBadAct.Header.Set("Content-Type", "application/json")
	rBadAct, _ := http.DefaultClient.Do(reqBadAct)
	if rBadAct.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 action 应返回 400，实际: %d", rBadAct.StatusCode)
	}
	_ = rBadAct.Body.Close()
}
