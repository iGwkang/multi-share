package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iGwkang/multi-share/internal/storage/clientdb"
)

func TestDeleteTransferTaskGuardsAndPartCleanup(t *testing.T) {
	eng, err := New(Options{
		DataDir:              t.TempDir(),
		Nickname:             "tester",
		DisableLAN:           true,
		DisableDefaultServer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	ctx := context.Background()
	nowMs := time.Now().UnixMilli()
	dir := t.TempDir()

	// 1. 活跃传输任务应拒绝删除并保留记录与 .part
	activePath := filepath.Join(dir, "active.bin")
	if err := os.WriteFile(activePath+".part", []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := eng.db.SaveTransferTask(ctx, &clientdb.TransferTaskRecord{
		TaskID: "t-active", Direction: "download", ShareID: "s1", Title: "active.bin",
		SavePath: activePath, Status: "running", CreatedAt: nowMs, UpdatedAt: nowMs,
	}); err != nil {
		t.Fatal(err)
	}
	eng.mu.Lock()
	eng.activeTransfers["t-active"] = &activeTransfer{cancel: func() {}}
	eng.mu.Unlock()
	if err := eng.DeleteTransferTask(ctx, "t-active", true); err == nil {
		t.Fatalf("运行中任务应拒绝删除")
	}
	if rec, _ := eng.db.GetTransferTask(ctx, "t-active"); rec == nil {
		t.Fatalf("运行中任务拒绝删除后应保留数据库记录")
	}
	if _, err := os.Stat(activePath + ".part"); err != nil {
		t.Fatalf("运行中任务拒绝删除后应保留 .part 文件: %v", err)
	}
	eng.mu.Lock()
	delete(eng.activeTransfers, "t-active")
	eng.mu.Unlock()

	// 2. 删除 .part 失败（非空目录）时返回错误且保留数据库记录
	failPath := filepath.Join(dir, "fail.bin")
	if err := os.MkdirAll(filepath.Join(failPath+".part", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := eng.db.SaveTransferTask(ctx, &clientdb.TransferTaskRecord{
		TaskID: "t-fail", Direction: "download", ShareID: "s2", Title: "fail.bin",
		SavePath: failPath, Status: "paused", CreatedAt: nowMs, UpdatedAt: nowMs,
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.DeleteTransferTask(ctx, "t-fail", true); err == nil {
		t.Fatalf("删除 .part 失败时应返回错误")
	}
	if rec, _ := eng.db.GetTransferTask(ctx, "t-fail"); rec == nil {
		t.Fatalf("删除 .part 失败时必须保留数据库记录")
	}

	// 3. .part 已不存在时 deleteFile=true 应视作成功并清理记录
	gonePath := filepath.Join(dir, "gone.bin")
	if err := eng.db.SaveTransferTask(ctx, &clientdb.TransferTaskRecord{
		TaskID: "t-gone", Direction: "download", ShareID: "s3", Title: "gone.bin",
		SavePath: gonePath, Status: "paused", CreatedAt: nowMs, UpdatedAt: nowMs,
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.DeleteTransferTask(ctx, "t-gone", true); err != nil {
		t.Fatalf(".part 不存在时应幂等移除记录，实际 err=%v", err)
	}
	if rec, _ := eng.db.GetTransferTask(ctx, "t-gone"); rec != nil {
		t.Fatalf("t-gone 记录应已移除")
	}
}
