package serverdb

import (
	"context"
	"testing"
	"time"

	"github.com/multi-share/multi-share/pkg/protocol"
)

func TestServerDBLifecycleAndPredicates(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("打开内存数据库失败: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UnixMilli()

	// 创建两个节点
	n1, err := db.UpsertNode(ctx, "node-1", "pub-1", "设备一", "prof-1", now, func() (string, error) { return "auto-1", nil })
	if err != nil || n1.PublicProfileToken != "prof-1" {
		t.Fatalf("注册 node-1 失败: %v", err)
	}
	_, err = db.UpsertNode(ctx, "node-2", "pub-2", "设备二", "prof-2", now, func() (string, error) { return "auto-2", nil })
	if err != nil {
		t.Fatalf("注册 node-2 失败: %v", err)
	}

	// 创建无密域与有密域
	if err := db.CreateDomain(ctx, &DomainRecord{Name: "open-room", HasPassword: false, CreatedAt: now, LastActiveAt: now, IdleTTLDays: 30}); err != nil {
		t.Fatalf("创建无密域失败: %v", err)
	}
	if err := db.CreateDomain(ctx, &DomainRecord{Name: "secret-room", HasPassword: true, PasswordHash: "phc", CreatedAt: now, LastActiveAt: now, IdleTTLDays: 30}); err != nil {
		t.Fatalf("创建有密域失败: %v", err)
	}

	// 1. 发布公开且符合个人主页条件的分享
	exp := now + int64(time.Hour/time.Millisecond)
	sPub := &ShareRecord{
		ShareID: "s-pub", ShareToken: "tok-pub", NodeID: "node-1", Kind: protocol.KindText,
		Title: "公开文本", TotalSize: 5, FileCount: 1, ManifestJSON: `{"entries":[]}`,
		VisibilityMode: protocol.VisibilitySelectedDomains, PublicProfileVisible: true,
		Domains: []string{"open-room"}, CreatedAt: now, UpdatedAt: now, ExpiresAt: &exp,
	}
	txt := &CachedTextRecord{ShareID: "s-pub", ContentBlob: []byte("hello"), ContentSize: 5, MimeType: "text/plain", ExpiresAt: &exp}
	if _, err := db.PublishShare(ctx, sPub, txt, 1024); err != nil {
		t.Fatalf("发布公开分享失败: %v", err)
	}

	// 2. 发布绑定有密域的分享（即便错误标了 public_profile_visible=1 也不得出现在个人主页）
	sSec := &ShareRecord{
		ShareID: "s-sec", ShareToken: "tok-sec", NodeID: "node-1", Kind: protocol.KindFile,
		Title: "", TotalSize: 10, FileCount: 1, ManifestJSON: `{"v":1,"enc":"abc"}`,
		VisibilityMode: protocol.VisibilitySelectedDomains, PublicProfileVisible: true, E2EEEnabled: true,
		Domains: []string{"secret-room"}, DomainWrappedKeys: map[string]string{"secret-room": "wk-123"},
		CreatedAt: now, UpdatedAt: now, ExpiresAt: &exp,
	}
	if _, err := db.PublishShare(ctx, sSec, nil, 1024); err != nil {
		t.Fatalf("发布加密分享失败: %v", err)
	}

	// 3. 跨节点 share_id 冲突必须返回 ErrShareIDConflict
	sConflict := &ShareRecord{
		ShareID: "s-pub", ShareToken: "tok-evil", NodeID: "node-2", Kind: protocol.KindText,
		Title: "抢占", ManifestJSON: `{}`, VisibilityMode: protocol.VisibilityLinkOnly,
		CreatedAt: now, UpdatedAt: now,
	}
	if _, err := db.PublishShare(ctx, sConflict, nil, 1024); err == nil || err.(*protocol.ProtocolError).Code != protocol.ErrShareIDConflict {
		t.Fatalf("期望 ErrShareIDConflict，实际: %v", err)
	}

	// 4. 验证个人主页 SQL 过滤谓词
	profItems, err := db.ListPublicProfileShares(ctx, "prof-1", now)
	if err != nil || len(profItems) != 1 || profItems[0].ShareID != "s-pub" {
		t.Fatalf("个人主页过滤错误，期望仅 s-pub，实际: %+v err=%v", profItems, err)
	}

	// 5. 验证域内快照携带 wrapped_key
	secList, err := db.ListDomainShares(ctx, "secret-room", now)
	if err != nil || len(secList) != 1 || secList[0].DomainWrappedKeys["secret-room"] != "wk-123" {
		t.Fatalf("域内分享应携带 wrapped_key，实际: %+v err=%v", secList, err)
	}

	// 6. 验证两阶段墓碑 GC 与原地 renew 保持 share_token
	expired, _, err := db.RunGC(ctx, exp+1000, 30, map[string]bool{"open-room": true, "secret-room": true})
	if err != nil || len(expired) != 2 {
		t.Fatalf("阶段 A 应过期 2 条分享，实际: %+v err=%v", expired, err)
	}
	if ct, _ := db.GetCachedText(ctx, "s-pub"); ct != nil {
		t.Fatalf("过期后 cached_texts 必须立即物理删除")
	}
	gotExp, _ := db.GetShareByToken(ctx, "tok-pub")
	if gotExp == nil || gotExp.Status != protocol.ShareStatusExpired {
		t.Fatalf("墓碑期内分享记录应保留且 status=expired")
	}
	if err := CheckShareActive(gotExp, exp+1000); err == nil || err.(*protocol.ProtocolError).Code != protocol.ErrShareExpired {
		t.Fatalf("墓碑期访问应返回 ErrShareExpired，实际: %v", err)
	}

	newExp := exp + int64(24*time.Hour/time.Millisecond)
	renewed, err := db.RenewShare(ctx, "node-1", &protocol.ShareRenewReq{
		ShareID: "s-pub", TTLPreset: "1d", ExpiresAt: &newExp, ResetDownloadCount: true, UpdatedAt: exp + 2000,
	}, &CachedTextRecord{ShareID: "s-pub", ContentBlob: []byte("hello-again"), ContentSize: 11, MimeType: "text/plain", ExpiresAt: &newExp}, 1024)
	if err != nil || renewed.ShareToken != "tok-pub" || renewed.Status != protocol.ShareStatusActive || !renewed.TextCached {
		t.Fatalf("墓碑原地续期失败或 token 变化: %+v err=%v", renewed, err)
	}

	// 7. 阶段 B 清理超期墓碑后 renew 返回 ErrShareNotFound
	_, _, err = db.RunGC(ctx, exp+1000+31*int64(24*time.Hour/time.Millisecond), 30, nil)
	if err != nil {
		t.Fatalf("阶段 B GC 失败: %v", err)
	}
	if _, err := db.RenewShare(ctx, "node-1", &protocol.ShareRenewReq{ShareID: "s-sec", ExpiresAt: &newExp, UpdatedAt: exp + 3000}, nil, 1024); err == nil || err.(*protocol.ProtocolError).Code != protocol.ErrShareNotFound {
		t.Fatalf("墓碑清理后 renew 应返回 ErrShareNotFound，实际: %v", err)
	}
}

func TestServerDBDownloadAcquireRelease(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UnixMilli()
	_, _ = db.UpsertNode(ctx, "n1", "p1", "nick", "prof1", now, func() (string, error) { return "x", nil })
	one := 1
	_, err = db.PublishShare(ctx, &ShareRecord{
		ShareID: "s1", ShareToken: "t1", NodeID: "n1", Kind: protocol.KindFile,
		Title: "一次性", ManifestJSON: `{"entries":[]}`, VisibilityMode: protocol.VisibilityLinkOnly,
		MaxDownloads: &one, CreatedAt: now, UpdatedAt: now,
	}, nil, 1024)
	if err != nil {
		t.Fatal(err)
	}
	ex, _, _, err := db.AcquireDownload(ctx, "n1", "s1", "tr-1", now)
	if err != nil || !ex {
		t.Fatalf("首次预扣应成功且 exhausted=true: ex=%v err=%v", ex, err)
	}
	if _, _, _, err := db.AcquireDownload(ctx, "n1", "s1", "tr-2", now); err == nil || err.(*protocol.ProtocolError).Code != protocol.ErrDownloadLimitReached {
		t.Fatalf("第二次预扣应返回 ErrDownloadLimitReached，实际: %v", err)
	}
	if err := db.ReleaseDownload(ctx, "n1", "s1", "tr-1"); err != nil {
		t.Fatal(err)
	}
	// 幂等再释一次不得变负
	_ = db.ReleaseDownload(ctx, "n1", "s1", "tr-1")
	if _, _, _, err := db.AcquireDownload(ctx, "n1", "s1", "tr-3", now); err != nil {
		t.Fatalf("回退后应允许再次预扣: %v", err)
	}
}
