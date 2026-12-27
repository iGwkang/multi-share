package clientdb

import (
	"context"
	"testing"
	"time"
)

func TestClientDBBasicCRUD(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("打开客户端数据库失败: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UnixMilli()

	id := &IdentityRecord{
		NodeID: "node-a", PublicKey: "pub-a", PrivateKeyEnc: []byte("enc"),
		Nickname: "我的电脑", PublicProfileToken: "prof-a", CreatedAt: now,
	}
	if err := db.SaveIdentity(ctx, id); err != nil {
		t.Fatal(err)
	}
	gotID, err := db.GetIdentity(ctx)
	if err != nil || gotID.NodeID != "node-a" {
		t.Fatalf("读取身份失败: %+v err=%v", gotID, err)
	}

	if err := db.SaveServer(ctx, &ServerRecord{
		ServerID: "srv-1", Name: "主服", BaseURL: "https://s1.example.com",
		Enabled: true, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveJoinedDomain(ctx, &JoinedDomainRecord{
		ServerID: "srv-1", DomainName: "room-a", HasPassword: true,
		AuthKeyEnc: []byte("ak"), E2EEKeyEnc: []byte("ek"), AutoJoin: true, LastJoinedAt: &now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveLocalShare(ctx, &LocalShareRecord{
		ShareID: "sh-1", Kind: "file", Title: "a.bin", ManifestJSON: `{}`,
		VisibilityMode: "selected_domains", PasscodeEnc: []byte("pc-enc"),
		TTLPreset: "7d", Status: "active", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveShareTarget(ctx, &ShareTargetRecord{
		ShareID: "sh-1", ServerID: "srv-1", DomainName: "room-a",
		ShareToken: "tok", ShareBaseURL: "https://s1.example.com/s/tok",
		ShareURL: "https://s1.example.com/s/tok#k=xyz", SyncState: "synced", UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	targets, err := db.ListShareTargets(ctx, "sh-1")
	if err != nil || len(targets) != 1 || targets[0].ShareURL != "https://s1.example.com/s/tok#k=xyz" {
		t.Fatalf("目标查询异常: %+v err=%v", targets, err)
	}
}
