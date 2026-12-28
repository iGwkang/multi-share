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
		DataDir:              t.TempDir(),
		Nickname:             "初始昵称",
		DisableLAN:           true,
		DisableDefaultServer: true,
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

	// 验证 DELETE /local/v1/servers 默认保留本地孤儿分享，以及 delete_orphan_shares=true 同步清理
	_ = eng.DB().SaveServer(context.Background(), &clientdb.ServerRecord{
		ServerID: "srv-keep", Name: "keep-srv", BaseURL: "https://keep.example.com", Enabled: true, CreatedAt: nowMs,
	})
	_ = eng.DB().SaveLocalShare(context.Background(), &clientdb.LocalShareRecord{
		ShareID: "sh-keep", Kind: "text", Title: "保留分享", ManifestJSON: `{}`,
		VisibilityMode: "link_only", TTLPreset: "7d", Status: "active", CreatedAt: nowMs, UpdatedAt: nowMs,
	})
	_ = eng.DB().SaveShareTarget(context.Background(), &clientdb.ShareTargetRecord{
		ShareID: "sh-keep", ServerID: "srv-keep", DomainName: "",
		ShareToken: "t1", ShareBaseURL: "https://keep.example.com/s/t1", ShareURL: "https://keep.example.com/s/t1",
		SyncState: "synced", UpdatedAt: nowMs,
	})
	reqDelKeep, _ := http.NewRequest("DELETE", base+"/local/v1/servers?id=srv-keep", nil)
	reqDelKeep.Header.Set("Authorization", "Bearer "+hs.Token)
	rDelKeep, err := http.DefaultClient.Do(reqDelKeep)
	if err != nil || rDelKeep.StatusCode != http.StatusOK {
		t.Fatalf("默认删除服务端失败: %v %v", rDelKeep, err)
	}
	_ = rDelKeep.Body.Close()
	if sh, _ := eng.DB().GetLocalShare(context.Background(), "sh-keep"); sh == nil {
		t.Fatalf("默认移除服务端时应保留本地分享记录以便迁移")
	}

	_ = eng.DB().SaveServer(context.Background(), &clientdb.ServerRecord{
		ServerID: "srv-drop", Name: "drop-srv", BaseURL: "https://drop.example.com", Enabled: true, CreatedAt: nowMs,
	})
	_ = eng.DB().SaveLocalShare(context.Background(), &clientdb.LocalShareRecord{
		ShareID: "sh-drop", Kind: "text", Title: "清理分享", ManifestJSON: `{}`,
		VisibilityMode: "link_only", TTLPreset: "7d", Status: "active", CreatedAt: nowMs, UpdatedAt: nowMs,
	})
	_ = eng.DB().SaveShareTarget(context.Background(), &clientdb.ShareTargetRecord{
		ShareID: "sh-drop", ServerID: "srv-drop", DomainName: "",
		ShareToken: "t2", ShareBaseURL: "https://drop.example.com/s/t2", ShareURL: "https://drop.example.com/s/t2",
		SyncState: "synced", UpdatedAt: nowMs,
	})
	reqDelDrop, _ := http.NewRequest("DELETE", base+"/local/v1/servers?id=srv-drop&delete_orphan_shares=true", nil)
	reqDelDrop.Header.Set("Authorization", "Bearer "+hs.Token)
	rDelDrop, err := http.DefaultClient.Do(reqDelDrop)
	if err != nil || rDelDrop.StatusCode != http.StatusOK {
		t.Fatalf("带清理参数删除服务端失败: %v %v", rDelDrop, err)
	}
	_ = rDelDrop.Body.Close()
	if sh, _ := eng.DB().GetLocalShare(context.Background(), "sh-drop"); sh != nil {
		t.Fatalf("delete_orphan_shares=true 时应同步清理仅关联该服务端的本地分享")
	}

	// 验证 republish-batch 空列表返回 400
	reqBatchEmpty, _ := http.NewRequest("POST", base+"/local/v1/shares/republish-batch", bytes.NewBufferString(`{"share_ids":[]}`))
	reqBatchEmpty.Header.Set("Authorization", "Bearer "+hs.Token)
	reqBatchEmpty.Header.Set("Content-Type", "application/json")
	rBatchEmpty, err := http.DefaultClient.Do(reqBatchEmpty)
	if err != nil || rBatchEmpty.StatusCode != http.StatusBadRequest {
		t.Fatalf("空批量重发请求应返回 400，实际: %v %v", rBatchEmpty, err)
	}
	_ = rBatchEmpty.Body.Close()

	// 验证 republish 不存在的 share_id 返回 404
	reqRepubMissing, _ := http.NewRequest("POST", base+"/local/v1/shares/republish", bytes.NewBufferString(`{"share_id":"not-exist"}`))
	reqRepubMissing.Header.Set("Authorization", "Bearer "+hs.Token)
	reqRepubMissing.Header.Set("Content-Type", "application/json")
	rRepubMissing, err := http.DefaultClient.Do(reqRepubMissing)
	if err != nil || rRepubMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("重发不存在的分享应返回 404，实际: %v %v", rRepubMissing, err)
	}
	_ = rRepubMissing.Body.Close()
}
