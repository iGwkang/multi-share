package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iGwkang/multi-share/internal/autostart"
	"github.com/iGwkang/multi-share/internal/core"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/transport/lan"
	"github.com/iGwkang/multi-share/pkg/protocol"
	"github.com/skip2/go-qrcode"
	"github.com/spf13/cobra"
)

var globalDataDir string

func openEngine(connect bool) (*core.Engine, error) {
	dir := globalDataDir
	if dir == "" {
		dir = core.DefaultCLIDataDir()
	}
	eng, err := core.New(core.Options{DataDir: dir})
	if err != nil {
		return nil, err
	}
	if connect {
		if err := eng.Start(); err != nil {
			_ = eng.Close()
			return nil, err
		}
		// 简短等待各已配置服务端完成握手与自动加域
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			st := eng.ListServerStatuses()
			if len(st) == 0 {
				break
			}
			allOK := true
			for _, s := range st {
				if !s.Connected {
					allOK = false
					break
				}
			}
			if allOK {
				time.Sleep(200 * time.Millisecond)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return eng, nil
}

func printErrAndExit(err error) {
	var pe *protocol.ProtocolError
	if errors.As(err, &pe) {
		fmt.Fprintf(os.Stderr, "%s\n", pe.Error())
	} else {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
	}
	os.Exit(1)
}

func main() {
	root := &cobra.Command{
		Use:   "mshare",
		Short: "multi-share 独立命令行客户端（与桌面 GUI 隔离）",
	}
	root.PersistentFlags().StringVar(&globalDataDir, "data-dir", "", "自定义 CLI 数据目录")

	root.AddCommand(
		newServerCmd(),
		newDomainCmd(),
		newShareCmd(),
		newListCmd(),
		newRepublishCmd(),
		newRenewCmd(),
		newRmCmd(),
		newGetCmd(),
		newLanCmd(),
		newServeCmd(),
		newAutostartCmd(),
		newTUICmd(),
	)
	if err := root.Execute(); err != nil {
		printErrAndExit(err)
	}
}

func newServerCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "server", Short: "管理自部署服务端"}

	var name, token string
	add := &cobra.Command{
		Use:   "add <url>",
		Short: "添加自部署服务端",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(false)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			rec, err := eng.AddServer(context.Background(), args[0], name, token)
			if err != nil {
				printErrAndExit(err)
			}
			fmt.Printf("已添加服务端: %s (%s) ID=%s\n", rec.Name, rec.BaseURL, rec.ServerID)
		},
	}
	add.Flags().StringVar(&name, "name", "", "服务端别名")
	add.Flags().StringVar(&token, "token", "", "可选服务端接入密钥 X-Server-Token")

	var asJSON bool
	ls := &cobra.Command{
		Use:   "ls",
		Short: "列出已配置服务端",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(false)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			list, err := eng.DB().ListServers(context.Background())
			if err != nil {
				printErrAndExit(err)
			}
			if asJSON {
				_ = json.NewEncoder(os.Stdout).Encode(list)
				return
			}
			for _, s := range list {
				fmt.Printf("%s\t%s\t%s\n", s.ServerID, s.Name, s.BaseURL)
			}
		},
	}
	ls.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	var deleteShares bool
	rm := &cobra.Command{
		Use:   "rm <name-or-id>",
		Short: "删除已配置服务端（默认保留本地分享记录以便迁移）",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(deleteShares)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			if err := eng.RemoveServerWithOptions(context.Background(), args[0], core.RemoveServerOptions{
				DeleteOrphanShares: deleteShares,
			}); err != nil {
				printErrAndExit(err)
			}
			fmt.Println("已删除服务端:", args[0])
		},
	}
	rm.Flags().BoolVar(&deleteShares, "delete-shares", false, "同时删除仅关联该服务端的本地分享记录")

	status := &cobra.Command{
		Use:   "status [name-or-id]",
		Short: "检查服务端连接与转发能力",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			for _, st := range eng.ListServerStatuses() {
				if len(args) > 0 && st.Name != args[0] && st.ServerID != args[0] {
					continue
				}
				relayTxt := "仅P2P"
				if st.Capabilities.RelayEnabled {
					relayTxt = "中转开"
				}
				fmt.Printf("%s (%s) 连接=%v [%s] 已加域=%v\n", st.Name, st.BaseURL, st.Connected, relayTxt, st.Domains)
			}
		},
	}

	cmd.AddCommand(add, ls, rm, status)
	return cmd
}

func newDomainCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "domain", Short: "管理域（房间）"}

	var serverRef string
	var pwdStdin, noPwd bool
	join := &cobra.Command{
		Use:   "join <domain-name>",
		Short: "加入或首次创建域（密码留空则为无密域）",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			pwd := ""
			if !noPwd {
				if pwdStdin {
					line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
					pwd = strings.TrimRight(line, "\r\n")
				} else if fi, err := os.Stdin.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
					fmt.Fprint(os.Stderr, "请输入域密码（留空表示无密码域）: ")
					line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
					pwd = strings.TrimRight(line, "\r\n")
				}
			}
			resp, err := eng.JoinDomain(context.Background(), serverRef, args[0], pwd)
			if err != nil {
				printErrAndExit(err)
			}
			mode := "无密域"
			if resp.HasPassword {
				mode = "加密域"
			}
			fmt.Printf("已加入域「%s」（%s，新建=%v，在线节点=%d）\n", resp.DomainName, mode, resp.Created, len(resp.Peers))
		},
	}
	join.Flags().StringVar(&serverRef, "server", "", "目标服务端别名或 ID")
	join.Flags().BoolVar(&pwdStdin, "password-stdin", false, "从标准输入读取域密码")
	join.Flags().BoolVar(&noPwd, "no-password", false, "显式以无密码方式加入")

	var asJSON bool
	var lsServerRef string
	ls := &cobra.Command{
		Use:   "ls",
		Short: "列出已加入域",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(false)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			filterServerID := ""
			if lsServerRef != "" {
				srvs, _ := eng.DB().ListServers(context.Background())
				for _, s := range srvs {
					if s.ServerID == lsServerRef || s.Name == lsServerRef || s.BaseURL == strings.TrimRight(lsServerRef, "/") {
						filterServerID = s.ServerID
						break
					}
				}
				if filterServerID == "" {
					filterServerID = lsServerRef
				}
			}
			list, err := eng.DB().ListJoinedDomains(context.Background(), filterServerID)
			if err != nil {
				printErrAndExit(err)
			}
			if asJSON {
				_ = json.NewEncoder(os.Stdout).Encode(list)
				return
			}
			for _, d := range list {
				mode := "无密"
				if d.HasPassword {
					mode = "加密"
				}
				fmt.Printf("%s\t%s\t%s\n", d.ServerID, d.DomainName, mode)
			}
		},
	}
	ls.Flags().StringVar(&lsServerRef, "server", "", "按服务端别名或 ID 过滤")
	ls.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	leave := &cobra.Command{
		Use:   "leave <domain-name>",
		Short: "退出域",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			if err := eng.LeaveDomain(context.Background(), serverRef, args[0]); err != nil {
				printErrAndExit(err)
			}
			fmt.Printf("已退出域「%s」\n", args[0])
		},
	}
	leave.Flags().StringVar(&serverRef, "server", "", "目标服务端别名或 ID")

	cmd.AddCommand(join, ls, leave)
	return cmd
}

func newShareCmd() *cobra.Command {
	var text, title, ttl, scope, domainsCSV, serversCSV, passcode, authDomain string
	var e2ee, reqDomainAuth, pubProfile, qrOut, asJSON, detachIfCached bool
	var maxDownloads int

	cmd := &cobra.Command{
		Use:   "share [path...|->]",
		Short: "发布文件、文件夹或纯文本分享（默认前台保持做种）",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()

			if passcode == "ask" {
				fmt.Fprint(os.Stderr, "请输入提取码: ")
				line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				passcode = strings.TrimSpace(line)
			}
			kind := protocol.KindFile
			opts := core.PublishOptions{
				Title:                title,
				TTLPreset:            ttl,
				E2EE:                 e2ee,
				Passcode:             passcode,
				RequireDomainAuth:    reqDomainAuth,
				AuthDomainName:       authDomain,
				PublicProfileVisible: pubProfile,
			}
			switch scope {
			case "all", "":
				opts.VisibilityMode = protocol.VisibilityAllDomains
			case "domains":
				opts.VisibilityMode = protocol.VisibilitySelectedDomains
			case "link":
				opts.VisibilityMode = protocol.VisibilityLinkOnly
			default:
				printErrAndExit(protocol.NewError(protocol.ErrBadRequest, "--scope 仅支持 all|domains|link"))
			}
			if domainsCSV != "" {
				opts.Domains = splitTrim(domainsCSV)
			}
			if serversCSV != "" {
				opts.ServerIDs = splitTrim(serversCSV)
			}
			if cmd.Flags().Changed("max-downloads") && maxDownloads > 0 {
				v := maxDownloads
				opts.MaxDownloads = &v
			}

			if text != "" || (len(args) == 1 && args[0] == "-") {
				kind = protocol.KindText
				if text == "" {
					b, err := io.ReadAll(os.Stdin)
					if err != nil {
						printErrAndExit(err)
					}
					text = string(b)
				}
				opts.Text = text
			} else if len(args) == 1 {
				st, err := os.Stat(args[0])
				if err != nil {
					printErrAndExit(protocol.NewError(protocol.ErrSourceFileMissing))
				}
				if st.IsDir() {
					kind = protocol.KindFolder
				}
				opts.Paths = args
			} else if len(args) > 1 {
				kind = protocol.KindMultiFile
				opts.Paths = args
			} else {
				printErrAndExit(protocol.NewError(protocol.ErrBadRequest, "请指定要分享的文件路径、-（stdin）或 --text"))
			}
			opts.Kind = kind

			res, err := eng.PublishShare(context.Background(), opts)
			if err != nil {
				printErrAndExit(err)
			}
			if asJSON {
				_ = json.NewEncoder(os.Stdout).Encode(res.URLs)
			} else {
				fmt.Printf("分享已发布 ID=%s 标题=%s\n", res.ShareID, res.Title)
				for _, u := range res.URLs {
					fmt.Printf("  [%s] %s\n", u.ServerName, u.ShareURL)
					if qrOut {
						if q, err := qrcode.New(u.ShareURL, qrcode.Low); err == nil {
							fmt.Println(q.ToSmallString(false))
						}
					}
				}
				for _, w := range res.Warnings {
					fmt.Fprintf(os.Stderr, "警告: %s\n", w)
				}
			}
			if detachIfCached && res.Kind == protocol.KindText && res.TextCached {
				return
			}
			fmt.Fprintln(os.Stderr, "正在保持前台做种，按 Ctrl+C 退出…")
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			<-ctx.Done()
		},
	}
	cmd.Flags().StringVar(&text, "text", "", "发布纯文本内容")
	cmd.Flags().StringVar(&title, "title", "", "分享标题")
	cmd.Flags().StringVar(&ttl, "ttl", "7d", "过期预设: 1d|3d|7d|30d|never")
	cmd.Flags().StringVar(&scope, "scope", "all", "可见范围: all|domains|link")
	cmd.Flags().StringVar(&domainsCSV, "domains", "", "指定域（逗号分隔，支持 server::domain）")
	cmd.Flags().StringVar(&serversCSV, "servers", "", "指定目标服务端（逗号分隔）")
	cmd.Flags().BoolVar(&e2ee, "e2ee", false, "启用严格端到端加密")
	cmd.Flags().StringVar(&passcode, "passcode", "", "可选提取码")
	cmd.Flags().BoolVar(&reqDomainAuth, "require-domain-auth", false, "打开 URL 时要求校验所属域密码")
	cmd.Flags().StringVar(&authDomain, "auth-domain", "", "限定校验域名称（可选）")
	cmd.Flags().IntVar(&maxDownloads, "max-downloads", 0, "限制最大下载次数（1=阅后即焚）")
	cmd.Flags().BoolVar(&pubProfile, "public-profile", false, "在个人分享主页公开展示")
	cmd.Flags().BoolVar(&qrOut, "qr", false, "在终端输出二维码")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 数组输出 ShareURL")
	cmd.Flags().BoolVar(&detachIfCached, "detach-if-cached", false, "若纯文本已成功暂存至服务端则立即退出")
	return cmd
}

func newListCmd() *cobra.Command {
	var statusFilter string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "查看我的本地分享列表",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(false)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			eng.RefreshShareSources(context.Background())
			list, err := eng.DB().ListLocalShares(context.Background(), statusFilter)
			if err != nil {
				printErrAndExit(err)
			}
			for i := range list {
				targets, _ := eng.DB().ListShareTargets(context.Background(), list[i].ShareID)
				list[i].Targets = targets
			}
			if asJSON {
				_ = json.NewEncoder(os.Stdout).Encode(list)
				return
			}
			for _, s := range list {
				targetInfo := fmt.Sprintf("urls=%d", len(s.Targets))
				if len(s.Targets) == 0 {
					targetInfo = "未发布(urls=0)"
				}
				fmt.Printf("%s\t%s\t%s\t%s\t%s\t%dB\n", s.ShareID, s.Status, targetInfo, s.Kind, s.Title, s.TotalSize)
			}
		},
	}
	cmd.Flags().StringVar(&statusFilter, "status", "all", "过滤状态: active|expired|all")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func newRepublishCmd() *cobra.Command {
	var scope, domainsCSV, serversCSV, ttl string
	var allUnpublished, asJSON bool
	cmd := &cobra.Command{
		Use:   "republish [share-id...]",
		Short: "将本地既有分享重新发布到指定服务端或域（支持单条与批量）",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			ctx := context.Background()

			shareIDs := append([]string(nil), args...)
			if allUnpublished {
				list, err := eng.DB().ListLocalShares(ctx, "all")
				if err != nil {
					printErrAndExit(err)
				}
				seen := make(map[string]bool, len(shareIDs))
				for _, id := range shareIDs {
					seen[id] = true
				}
				for _, s := range list {
					if s.Status == "source_missing" || s.Status == "source_modified" {
						continue
					}
					targets, _ := eng.DB().ListShareTargets(ctx, s.ShareID)
					if len(targets) == 0 && !seen[s.ShareID] {
						seen[s.ShareID] = true
						shareIDs = append(shareIDs, s.ShareID)
					}
				}
			}
			if len(shareIDs) == 0 {
				printErrAndExit(errors.New("请指定至少一个 share-id，或使用 --all-unpublished 自动选择全部未发布分享"))
			}

			vis := ""
			switch strings.ToLower(strings.TrimSpace(scope)) {
			case "":
				vis = ""
			case "all", protocol.VisibilityAllDomains:
				vis = protocol.VisibilityAllDomains
			case "domains", protocol.VisibilitySelectedDomains:
				vis = protocol.VisibilitySelectedDomains
			case "link", protocol.VisibilityLinkOnly:
				vis = protocol.VisibilityLinkOnly
			default:
				printErrAndExit(errors.New("无效的 --scope，仅支持 all|domains|link"))
			}
			var domains, servers []string
			if domainsCSV != "" {
				for _, d := range strings.Split(domainsCSV, ",") {
					if s := strings.TrimSpace(d); s != "" {
						domains = append(domains, s)
					}
				}
			}
			if serversCSV != "" {
				for _, sv := range strings.Split(serversCSV, ",") {
					if s := strings.TrimSpace(sv); s != "" {
						servers = append(servers, s)
					}
				}
			}

			if len(shareIDs) == 1 && !allUnpublished {
				res, err := eng.RepublishShare(ctx, core.RepublishShareOptions{
					ShareID:        shareIDs[0],
					VisibilityMode: vis,
					Domains:        domains,
					ServerIDs:      servers,
					TTLPreset:      ttl,
				})
				if err != nil {
					printErrAndExit(err)
				}
				if asJSON {
					_ = json.NewEncoder(os.Stdout).Encode(res)
					return
				}
				fmt.Printf("已重新发布分享：%s (%s)\n", res.Title, res.ShareID)
				for _, u := range res.URLs {
					fmt.Printf("  [%s] %s\n", u.ServerName, u.ShareURL)
				}
				for _, w := range res.Warnings {
					fmt.Fprintf(os.Stderr, "警告: %s\n", w)
				}
				return
			}

			batchRes, err := eng.BatchRepublishShares(ctx, core.BatchRepublishOptions{
				ShareIDs:       shareIDs,
				VisibilityMode: vis,
				Domains:        domains,
				ServerIDs:      servers,
				TTLPreset:      ttl,
			})
			if err != nil {
				printErrAndExit(err)
			}
			if asJSON {
				_ = json.NewEncoder(os.Stdout).Encode(batchRes)
				return
			}
			fmt.Printf("批量重新发布完成：成功 %d 条，失败 %d 条\n", batchRes.Succeeded, batchRes.Failed)
			for _, item := range batchRes.Results {
				if item.OK {
					fmt.Printf("  [成功] %s (%s)\n", item.Title, item.ShareID)
					for _, u := range item.URLs {
						fmt.Printf("    [%s] %s\n", u.ServerName, u.ShareURL)
					}
				} else {
					fmt.Printf("  [失败] %s (%s): %s\n", item.Title, item.ShareID, item.Error)
				}
			}
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "", "覆盖可见范围: all|domains|link（留空沿用原设置）")
	cmd.Flags().StringVar(&domainsCSV, "domains", "", "指定域（逗号分隔，支持 server::domain）")
	cmd.Flags().StringVar(&serversCSV, "servers", "", "指定目标服务端（逗号分隔）")
	cmd.Flags().StringVar(&ttl, "ttl", "", "可选覆盖有效期: 1d|3d|7d|30d|never")
	cmd.Flags().BoolVar(&allUnpublished, "all-unpublished", false, "自动重新发布全部未发布（URL 数为 0）的活跃本地分享")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func newRenewCmd() *cobra.Command {
	var ttl string
	var resetDL bool
	cmd := &cobra.Command{
		Use:   "renew <share-id>",
		Short: "续期已过期或活跃的分享",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			urls, rebuilt, err := eng.RenewShare(context.Background(), args[0], ttl, resetDL)
			if err != nil {
				printErrAndExit(err)
			}
			if rebuilt {
				fmt.Println("服务端墓碑已清理，已自动重新发布并生成新链接：")
			} else {
				fmt.Println("续期成功，已保留原链接：")
			}
			for _, u := range urls {
				fmt.Printf("  [%s] %s\n", u.ServerName, u.ShareURL)
			}
		},
	}
	cmd.Flags().StringVar(&ttl, "ttl", "7d", "新过期预设: 1d|3d|7d|30d|never")
	cmd.Flags().BoolVar(&resetDL, "reset-downloads", true, "重置已下载次数")
	return cmd
}

func newRmCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm <share-id>",
		Short: "删除指定分享",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			if err := eng.DeleteShare(context.Background(), args[0]); err != nil {
				printErrAndExit(err)
			}
			fmt.Println("已删除分享:", args[0])
		},
	}
}

func newGetCmd() *cobra.Command {
	var outDir, passcode, domainName, domainPwd string
	var fileIdx uint32
	var zipMode bool
	cmd := &cobra.Command{
		Use:   "get <url|share-id>",
		Short: "下载或获取分享内容（支持 https://、multishare:// 或域内 share_id）",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			savePath, mode, err := eng.DownloadLink(context.Background(), core.DownloadLinkOptions{
				RawURL:         args[0],
				OutputDir:      outDir,
				Passcode:       passcode,
				DomainName:     domainName,
				DomainPassword: domainPwd,
				FileIndex:      fileIdx,
				ZipMode:        zipMode,
			})
			if err != nil {
				printErrAndExit(err)
			}
			fmt.Printf("下载完成（链路=%s）：%s\n", mode, savePath)
		},
	}
	cmd.Flags().StringVarP(&outDir, "output", "o", ".", "输出目录")
	cmd.Flags().StringVar(&passcode, "passcode", "", "提取码")
	cmd.Flags().StringVar(&domainName, "domain", "", "所属域名（开启域鉴权时）")
	cmd.Flags().StringVar(&domainPwd, "domain-pass", "", "域密码")
	cmd.Flags().Uint32Var(&fileIdx, "file-idx", 0, "多文件/文件夹时指定文件索引")
	cmd.Flags().BoolVar(&zipMode, "zip", false, "以 ZIP 打包下载")
	return cmd
}

func newLanCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "lan", Short: "显式开关局域网零服务器直连模式"}

	var nick string
	var usePin bool
	start := &cobra.Command{
		Use:   "start",
		Short: "开启局域网零服务器直连广播",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(false)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			if nick != "" {
				_ = eng.SetNickname(context.Background(), nick)
			}
			pin := ""
			if usePin {
				b, _ := crypto.RandomBytes(3)
				pin = fmt.Sprintf("%06d", (int(b[0])<<16|int(b[1])<<8|int(b[2]))%1000000)
				fmt.Printf("本次配对确认码: %s\n", pin)
			}
			port, err := eng.ToggleLANOpenMode(true, pin)
			if err != nil {
				printErrAndExit(err)
			}
			fmt.Printf("已开启局域网零服务器模式（端口=%d，昵称=%s），按 Ctrl+C 退出…\n", port, firstNonEmpty(nick, eng.Nickname()))
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			<-ctx.Done()
		},
	}
	start.Flags().StringVar(&nick, "nick", "", "广播设备昵称")
	start.Flags().BoolVar(&usePin, "pin", false, "生成 6 位配对确认码")

	discover := &cobra.Command{
		Use:   "discover",
		Short: "扫描局域网零服务器设备",
		Run: func(cmd *cobra.Command, args []string) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			peers, err := (lan.ZeroconfDiscovery{}).Browse(ctx)
			if err != nil {
				printErrAndExit(err)
			}
			for _, p := range peers {
				if p.Mode == "lan-open" {
					fmt.Printf("%s\t%s:%d\n", p.Nickname, p.Host, p.Port)
				}
			}
		},
	}

	cmd.AddCommand(start, discover)
	return cmd
}

func newServeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "非交互驻留做种全部活跃分享",
		Run: func(cmd *cobra.Command, args []string) {
			eng, err := openEngine(true)
			if err != nil {
				printErrAndExit(err)
			}
			defer eng.Close()
			fmt.Printf("mshare 驻留做种中，NodeID=%s\n", eng.NodeID())
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			<-ctx.Done()
		},
	}
}

func cliAutostartSpec(startNow bool) (autostart.Spec, error) {
	var args []string
	if strings.TrimSpace(globalDataDir) != "" {
		absDir, err := filepath.Abs(globalDataDir)
		if err != nil {
			return autostart.Spec{}, fmt.Errorf("解析 --data-dir 路径失败: %w", err)
		}
		args = append(args, "--data-dir", absDir)
	}
	args = append(args, "serve")
	return autostart.Spec{
		Kind:        autostart.KindCLI,
		Name:        "multi-share-cli",
		DisplayName: "multi-share CLI",
		Description: "multi-share 独立 CLI 驻留做种服务",
		Args:        args,
		Scope:       autostart.ScopeUser,
		StartNow:    startNow,
	}, nil
}

func printCLIAutostartStatus(w io.Writer, st autostart.Status, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return
	}
	stateText := "未开启"
	if st.Enabled {
		stateText = "已开启"
	}
	fmt.Fprintf(w, "开机自启动: %s\n", stateText)
	fmt.Fprintf(w, "实现方式:   %s (scope=%s)\n", st.Backend, st.Scope)
	fmt.Fprintf(w, "配置位置:   %s\n", st.TargetPath)
	if st.Command != "" {
		fmt.Fprintf(w, "启动命令:   %s\n", st.Command)
	}
	if st.Detail != "" {
		fmt.Fprintf(w, "状态说明:   %s\n", st.Detail)
	}
}

func newAutostartCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "autostart",
		Short: "管理 CLI 后台做种（mshare serve）的开机自启动",
		Run: func(cmd *cobra.Command, args []string) {
			spec, err := cliAutostartSpec(false)
			if err != nil {
				printErrAndExit(err)
			}
			st, err := autostart.Query(spec)
			if err != nil {
				printErrAndExit(err)
			}
			printCLIAutostartStatus(cmd.OutOrStdout(), st, asJSON)
		},
	}
	cmd.PersistentFlags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出真实状态")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "查询当前系统真实的开机自启动状态",
		Run: func(cmd *cobra.Command, args []string) {
			spec, err := cliAutostartSpec(false)
			if err != nil {
				printErrAndExit(err)
			}
			st, err := autostart.Query(spec)
			if err != nil {
				printErrAndExit(err)
			}
			printCLIAutostartStatus(cmd.OutOrStdout(), st, asJSON)
		},
	}

	var enableNow bool
	enableCmd := &cobra.Command{
		Use:     "enable",
		Aliases: []string{"on"},
		Short:   "开启 CLI 开机自启动（随系统登录自动运行 mshare serve）",
		Run: func(cmd *cobra.Command, args []string) {
			spec, err := cliAutostartSpec(enableNow)
			if err != nil {
				printErrAndExit(err)
			}
			st, err := autostart.Enable(spec)
			if err != nil {
				printErrAndExit(err)
			}
			printCLIAutostartStatus(cmd.OutOrStdout(), st, asJSON)
		},
	}
	enableCmd.Flags().BoolVar(&enableNow, "now", false, "启用后立即启动后台服务（Linux systemd / macOS launchd）")

	var disableNow bool
	disableCmd := &cobra.Command{
		Use:     "disable",
		Aliases: []string{"off"},
		Short:   "关闭 CLI 开机自启动",
		Run: func(cmd *cobra.Command, args []string) {
			spec, err := cliAutostartSpec(disableNow)
			if err != nil {
				printErrAndExit(err)
			}
			st, err := autostart.Disable(spec)
			if err != nil {
				printErrAndExit(err)
			}
			printCLIAutostartStatus(cmd.OutOrStdout(), st, asJSON)
		},
	}
	disableCmd.Flags().BoolVar(&disableNow, "now", false, "关闭的同时停止后台服务（Linux systemd）")

	cmd.AddCommand(statusCmd, enableCmd, disableCmd)
	return cmd
}

func splitTrim(csv string) []string {
	var out []string
	for _, p := range strings.Split(csv, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
