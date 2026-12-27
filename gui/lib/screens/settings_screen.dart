import 'dart:async';
import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../state/app_state.dart';
import '../theme/app_theme.dart';
import '../widgets/ui_kit.dart';

/// 设置页：外观主题、设备身份与昵称、默认下载目录、服务端管理、个人分享主页 `/u/<public_profile_token>`、桌面深链注册与托盘退出控制。
class SettingsScreen extends StatefulWidget {
  final AppState state;
  final VoidCallback? onQuitApp;

  const SettingsScreen({super.key, required this.state, this.onQuitApp});

  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  final _nickCtrl = TextEditingController();

  @override
  void initState() {
    super.initState();
    _nickCtrl.text = widget.state.status?.nickname ?? '';
    if (widget.state.platform.isDesktop) {
      unawaited(widget.state.refreshAutostartStatus());
    }
  }

  @override
  void dispose() {
    _nickCtrl.dispose();
    super.dispose();
  }

  Future<void> _confirmRemoveServer(BuildContext context, String serverId, String serverName) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (dctx) => AlertDialog(
        title: const Text('移除服务端'),
        content: Text('确定移除服务端「$serverName」吗？移除后该服务端上的域连接将被断开。'),
        actions: [
          TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: AppColors.of(dctx).danger),
            onPressed: () => Navigator.of(dctx).pop(true),
            child: const Text('确认移除'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await widget.state.api?.removeServer(serverId);
      await widget.state.refreshAll();
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final st = widget.state.status;
    if (st != null && _nickCtrl.text.isEmpty) {
      _nickCtrl.text = st.nickname;
    }

    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(24, 22, 24, 28),
      child: Align(
        alignment: Alignment.topLeft,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 900),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const PageHeader(
                title: '设置',
                subtitle: '外观主题、节点身份、下载存储路径与自部署服务端管理',
              ),

              // 外观主题切换
              SectionCard(
                child: LayoutBuilder(
                  builder: (context, constraints) {
                    final compact = constraints.maxWidth < 540;
                    final titleBlock = Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('界面外观主题', style: textTheme.titleMedium),
                        const SizedBox(height: 3),
                        Text(
                          '自由切换深色、浅色或跟随操作系统外观',
                          style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                        ),
                      ],
                    );
                    final selector = SegmentedButton<ThemeMode>(
                      showSelectedIcon: false,
                      segments: const [
                        ButtonSegment(value: ThemeMode.dark, icon: Icon(Icons.dark_mode_outlined, size: 16), label: Text('深色')),
                        ButtonSegment(value: ThemeMode.light, icon: Icon(Icons.light_mode_outlined, size: 16), label: Text('浅色')),
                        ButtonSegment(value: ThemeMode.system, icon: Icon(Icons.brightness_auto_outlined, size: 16), label: Text('跟随系统')),
                      ],
                      selected: {widget.state.themeMode},
                      onSelectionChanged: (s) => widget.state.setThemeMode(s.first),
                    );
                    if (compact) {
                      return Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          titleBlock,
                          const SizedBox(height: 12),
                          SizedBox(width: double.infinity, child: selector),
                        ],
                      );
                    }
                    return Row(
                      children: [
                        Expanded(child: titleBlock),
                        const SizedBox(width: 12),
                        selector,
                      ],
                    );
                  },
                ),
              ),
              const SizedBox(height: 14),

              // 节点身份与昵称
              SectionCard(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Wrap(
                      spacing: 8,
                      runSpacing: 6,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Text('节点身份', style: textTheme.titleMedium),
                        const StatusPill(label: '与独立 CLI 数据隔离', tone: PillTone.neutral),
                        if (st?.version.isNotEmpty == true)
                          StatusPill(label: '核心 v${st!.version}', tone: PillTone.info),
                      ],
                    ),
                    const SizedBox(height: 12),
                    Container(
                      width: double.infinity,
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                      decoration: BoxDecoration(
                        color: c.surfaceRecessed,
                        borderRadius: BorderRadius.circular(10),
                        border: Border.all(color: c.border),
                      ),
                      child: Row(
                        children: [
                          Text('NodeID', style: textTheme.labelSmall?.copyWith(color: c.textMuted)),
                          const SizedBox(width: 10),
                          Expanded(
                            child: SelectableText(
                              st?.nodeId ?? '-',
                              style: AppTypography.mono(context, fontSize: 12, color: c.textPrimary),
                            ),
                          ),
                          if (st != null && st.nodeId.isNotEmpty)
                            IconButton(
                              tooltip: '复制 NodeID',
                              visualDensity: VisualDensity.compact,
                              icon: const Icon(Icons.copy_rounded, size: 17),
                              onPressed: () {
                                Clipboard.setData(ClipboardData(text: st.nodeId));
                                ScaffoldMessenger.of(context).showSnackBar(
                                  const SnackBar(content: Text('已复制 NodeID')),
                                );
                              },
                            ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 14),
                    Row(
                      children: [
                        Expanded(
                          child: TextField(
                            controller: _nickCtrl,
                            decoration: const InputDecoration(
                              labelText: '设备昵称（显示在域内设备列表与分享信息中）',
                            ),
                          ),
                        ),
                        const SizedBox(width: 10),
                        FilledButton(
                          onPressed: () async {
                            final n = _nickCtrl.text.trim();
                            if (n.isEmpty) return;
                            await widget.state.api?.updateNickname(n);
                            await widget.state.refreshAll();
                            if (!context.mounted) return;
                            ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('设备昵称已保存')));
                          },
                          child: const Text('保存昵称'),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 14),

              // 默认下载目录
              SectionCard(
                child: Row(
                  children: [
                    Container(
                      width: 38,
                      height: 38,
                      decoration: BoxDecoration(
                        color: c.accent.withValues(alpha: 0.14),
                        borderRadius: BorderRadius.circular(10),
                      ),
                      child: Icon(Icons.folder_outlined, color: c.accent, size: 20),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text('默认下载目录', style: textTheme.titleSmall),
                          const SizedBox(height: 3),
                          Text(
                            widget.state.defaultDownloadDir,
                            style: AppTypography.mono(context, fontSize: 12, color: c.textSecondary),
                            overflow: TextOverflow.ellipsis,
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(width: 12),
                    OutlinedButton.icon(
                      onPressed: () async {
                        // ignore: deprecated_member_use
                        final dir = await FilePicker.getDirectoryPath(dialogTitle: '选择默认下载目录');
                        if (dir != null) widget.state.setDefaultDownloadDir(dir);
                      },
                      icon: const Icon(Icons.drive_file_move_outlined, size: 17),
                      label: const Text('更改目录'),
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 14),

              // 服务端管理
              SectionCard(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text('已配置服务端', style: textTheme.titleMedium),
                        const SizedBox(width: 8),
                        StatusPill(label: '${st?.servers.length ?? 0} 个', tone: PillTone.neutral),
                      ],
                    ),
                    const SizedBox(height: 10),
                    if (st == null || st.servers.isEmpty)
                      Text('暂无已配置服务端，可在「域与发现」页点击添加服务端。', style: textTheme.bodySmall?.copyWith(color: c.textMuted))
                    else
                      Column(
                        children: [
                          for (var i = 0; i < st.servers.length; i++) ...[
                            if (i > 0) Divider(color: c.border),
                            Padding(
                              padding: const EdgeInsets.symmetric(vertical: 10),
                              child: Row(
                                children: [
                                  Container(
                                    width: 36,
                                    height: 36,
                                    decoration: BoxDecoration(
                                      color: st.servers[i].connected ? c.successSoft : c.surfaceRecessed,
                                      borderRadius: BorderRadius.circular(10),
                                    ),
                                    child: Icon(
                                      Icons.dns_rounded,
                                      size: 19,
                                      color: st.servers[i].connected ? c.successText : c.textMuted,
                                    ),
                                  ),
                                  const SizedBox(width: 12),
                                  Expanded(
                                    child: Column(
                                      crossAxisAlignment: CrossAxisAlignment.start,
                                      children: [
                                        Wrap(
                                          spacing: 8,
                                          crossAxisAlignment: WrapCrossAlignment.center,
                                          children: [
                                            Text(st.servers[i].name, style: textTheme.titleSmall),
                                            StatusPill(
                                              label: st.servers[i].connected ? '在线' : '离线',
                                              tone: st.servers[i].connected ? PillTone.success : PillTone.neutral,
                                              showDot: true,
                                            ),
                                            StatusPill(
                                              label: st.servers[i].capabilities.relayEnabled ? '中转开' : '仅 P2P',
                                              tone: st.servers[i].capabilities.relayEnabled ? PillTone.info : PillTone.neutral,
                                            ),
                                          ],
                                        ),
                                        const SizedBox(height: 3),
                                        Text(
                                          st.servers[i].baseUrl,
                                          style: AppTypography.mono(context, fontSize: 12, color: c.textSecondary),
                                        ),
                                      ],
                                    ),
                                  ),
                                  IconButton(
                                    tooltip: '删除服务端',
                                    icon: Icon(Icons.delete_outline_rounded, color: c.dangerText),
                                    onPressed: () => _confirmRemoveServer(
                                      context,
                                      st.servers[i].serverId,
                                      st.servers[i].name,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ],
                        ],
                      ),
                  ],
                ),
              ),
              const SizedBox(height: 14),

              // 个人分享主页链接
              SectionCard(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('个人分享主页链接', style: textTheme.titleMedium),
                    const SizedBox(height: 4),
                    Text(
                      '仅展示明确标记公开、未加密、非单独分享且未绑定有密码域的活跃条目（路径 /u/<public_profile_token>）。',
                      style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                    ),
                    const SizedBox(height: 12),
                    if (st == null || st.servers.isEmpty)
                      Text('请先添加至少一个服务端', style: textTheme.bodySmall?.copyWith(color: c.textMuted))
                    else
                      Column(
                        children: [
                          for (var i = 0; i < st.servers.length; i++) ...[
                            if (i > 0) const SizedBox(height: 8),
                            Container(
                              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                              decoration: BoxDecoration(
                                color: c.surfaceRecessed,
                                borderRadius: BorderRadius.circular(10),
                                border: Border.all(color: c.border),
                              ),
                              child: Row(
                                children: [
                                  Expanded(
                                    child: Column(
                                      crossAxisAlignment: CrossAxisAlignment.start,
                                      children: [
                                        Text(st.servers[i].name, style: textTheme.labelLarge),
                                        const SizedBox(height: 2),
                                        SelectableText(
                                          '${st.servers[i].baseUrl}/u/${st.publicProfileToken}',
                                          style: AppTypography.mono(context, fontSize: 12, color: c.textSecondary),
                                        ),
                                      ],
                                    ),
                                  ),
                                  IconButton(
                                    tooltip: '复制链接',
                                    icon: const Icon(Icons.copy_rounded, size: 18),
                                    onPressed: () {
                                      Clipboard.setData(
                                        ClipboardData(text: '${st.servers[i].baseUrl}/u/${st.publicProfileToken}'),
                                      );
                                      ScaffoldMessenger.of(context).showSnackBar(
                                        const SnackBar(content: Text('已复制个人主页链接')),
                                      );
                                    },
                                  ),
                                  IconButton(
                                    tooltip: '查看二维码',
                                    icon: const Icon(Icons.qr_code_rounded, size: 19),
                                    onPressed: () {
                                      final url = '${st.servers[i].baseUrl}/u/${st.publicProfileToken}';
                                      showDialog<void>(
                                        context: context,
                                        builder: (_) => AlertDialog(
                                          title: Text('${st.servers[i].name} 个人主页二维码'),
                                          content: Column(
                                            mainAxisSize: MainAxisSize.min,
                                            children: [
                                              Container(
                                                padding: const EdgeInsets.all(12),
                                                decoration: BoxDecoration(
                                                  color: Colors.white,
                                                  borderRadius: BorderRadius.circular(12),
                                                ),
                                                child: SizedBox(
                                                  width: 210,
                                                  height: 210,
                                                  child: QrImageView(data: url, backgroundColor: Colors.white),
                                                ),
                                              ),
                                              const SizedBox(height: 12),
                                              SelectableText(
                                                url,
                                                style: AppTypography.mono(context, fontSize: 11.5, color: c.textSecondary),
                                                textAlign: TextAlign.center,
                                              ),
                                            ],
                                          ),
                                          actions: [
                                            TextButton(onPressed: () => Navigator.of(context).pop(), child: const Text('关闭')),
                                          ],
                                        ),
                                      );
                                    },
                                  ),
                                ],
                              ),
                            ),
                          ],
                        ],
                      ),
                  ],
                ),
              ),

              // 桌面端深链协议注册
              if (Platform.isWindows || Platform.isLinux) ...[
                const SizedBox(height: 14),
                SectionCard(
                  child: Row(
                    children: [
                      Container(
                        width: 38,
                        height: 38,
                        decoration: BoxDecoration(
                          color: c.e2eeSoft,
                          borderRadius: BorderRadius.circular(10),
                        ),
                        child: Icon(Icons.open_in_new_rounded, color: c.e2eeText, size: 20),
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text('注册 multishare:// 系统深链协议', style: textTheme.titleSmall),
                            const SizedBox(height: 3),
                            Text(
                              Platform.isWindows
                                  ? '写入 HKCU\\Software\\Classes\\multishare，使浏览器按钮可一键唤起本应用'
                                  : '写入 ~/.local/share/applications/multi-share.desktop 并执行 xdg-mime 注册协议',
                              style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      FilledButton.tonal(
                        onPressed: () async {
                          final ok = Platform.isWindows
                              ? await widget.state.platform.registerWindowsProtocol()
                              : await widget.state.platform.registerLinuxProtocol();
                          if (!context.mounted) return;
                          ScaffoldMessenger.of(context).showSnackBar(
                            SnackBar(content: Text(ok ? '已成功注册 multishare:// 协议' : '注册协议失败')),
                          );
                        },
                        child: const Text('立即注册'),
                      ),
                    ],
                  ),
                ),
              ],

              // 桌面端开机自启动、系统托盘保活与退出控制
              if (widget.state.platform.isDesktop) ...[
                const SizedBox(height: 14),
                SectionCard(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Expanded(
                            child: Text('开机自启动、托盘与退出', style: textTheme.titleMedium),
                          ),
                          StatusPill(
                            key: const Key('pill_autostart_status'),
                            label: widget.state.autostartStatus == null
                                ? '检测中'
                                : (widget.state.autostartEnabled ? '自启动已开启' : '自启动未开启'),
                            tone: widget.state.autostartStatus == null
                                ? PillTone.neutral
                                : (widget.state.autostartEnabled ? PillTone.success : PillTone.neutral),
                            showDot: widget.state.autostartStatus != null,
                          ),
                        ],
                      ),
                      const SizedBox(height: 8),
                      SwitchListTile(
                        key: const Key('switch_autostart'),
                        contentPadding: EdgeInsets.zero,
                        title: Text('开机自动启动 multi-share', style: textTheme.titleSmall),
                        subtitle: Text(
                          widget.state.autostartStatus?.detail.isNotEmpty == true
                              ? widget.state.autostartStatus!.detail
                              : '随操作系统登录自动启动（按钮状态实时读取自系统真实启动项配置）',
                          style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                        ),
                        value: widget.state.autostartEnabled,
                        onChanged: widget.state.autostartBusy
                            ? null
                            : (v) async {
                                final res = await widget.state.setAutostartEnabled(v);
                                if (!context.mounted) return;
                                final msg = res.ok
                                    ? (res.status?.enabled == true ? '已开启开机自启动' : '已关闭开机自启动')
                                    : (res.error ?? '切换开机自启动失败');
                                ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
                              },
                      ),
                      Divider(color: c.border),
                      SwitchListTile(
                        key: const Key('switch_minimize_to_tray'),
                        contentPadding: EdgeInsets.zero,
                        title: Text('关闭窗口时最小化到系统托盘', style: textTheme.titleSmall),
                        subtitle: Text(
                          '开启后点击关闭按钮将隐藏到托盘后台保活做种；关闭后点击关闭按钮将直接退出应用',
                          style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                        ),
                        value: widget.state.minimizeToTrayOnClose,
                        onChanged: (v) => widget.state.setMinimizeToTrayOnClose(v),
                      ),
                      Divider(color: c.border),
                      const SizedBox(height: 8),
                      LayoutBuilder(
                        builder: (context, constraints) {
                          final compact = constraints.maxWidth < 540;
                          final descBlock = Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('彻底退出 multi-share', style: textTheme.titleSmall),
                              const SizedBox(height: 3),
                              Text(
                                '停止本地核心进程并移除系统托盘图标；也可右键点击系统托盘图标选择「退出 multi-share」',
                                style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                              ),
                            ],
                          );
                          final quitBtn = OutlinedButton.icon(
                            key: const Key('btn_settings_quit'),
                            style: OutlinedButton.styleFrom(
                              foregroundColor: c.dangerText,
                              side: BorderSide(color: c.danger.withValues(alpha: 0.45)),
                            ),
                            onPressed: () {
                              final cb = widget.onQuitApp;
                              if (cb != null) {
                                cb();
                              } else {
                                unawaited(widget.state.platform.requestQuit());
                              }
                            },
                            icon: const Icon(Icons.power_settings_new_rounded, size: 18),
                            label: const Text('退出应用'),
                          );
                          if (compact) {
                            return Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                descBlock,
                                const SizedBox(height: 12),
                                quitBtn,
                              ],
                            );
                          }
                          return Row(
                            children: [
                              Expanded(child: descBlock),
                              const SizedBox(width: 12),
                              quitBtn,
                            ],
                          );
                        },
                      ),
                    ],
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
