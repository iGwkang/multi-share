import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../state/app_state.dart';

/// 设置页：设备身份与昵称、默认下载目录、服务端管理、个人分享主页 `/u/<public_profile_token>`、桌面深链注册。
class SettingsScreen extends StatefulWidget {
  final AppState state;

  const SettingsScreen({super.key, required this.state});

  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  final _nickCtrl = TextEditingController();

  @override
  void initState() {
    super.initState();
    _nickCtrl.text = widget.state.status?.nickname ?? '';
  }

  @override
  void dispose() {
    _nickCtrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final st = widget.state.status;
    if (st != null && _nickCtrl.text.isEmpty) {
      _nickCtrl.text = st.nickname;
    }
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text('节点身份（与独立 CLI 完全隔离）', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600)),
                const SizedBox(height: 8),
                SelectableText('NodeID：${st?.nodeId ?? '-'}', style: const TextStyle(fontSize: 12)),
                const SizedBox(height: 4),
                SelectableText('版本：${st?.version ?? '-'}', style: const TextStyle(fontSize: 12, color: Colors.grey)),
                const SizedBox(height: 12),
                Row(
                  children: [
                    Expanded(
                      child: TextField(
                        controller: _nickCtrl,
                        decoration: const InputDecoration(
                          labelText: '设备昵称',
                          border: OutlineInputBorder(),
                          isDense: true,
                        ),
                      ),
                    ),
                    const SizedBox(width: 8),
                    FilledButton(
                      onPressed: () async {
                        final n = _nickCtrl.text.trim();
                        if (n.isEmpty) return;
                        await widget.state.api?.updateNickname(n);
                        await widget.state.refreshAll();
                        if (!context.mounted) return;
                        ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('昵称已保存')));
                      },
                      child: const Text('保存'),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 12),
        Card(
          child: ListTile(
            title: const Text('默认下载目录'),
            subtitle: Text(widget.state.defaultDownloadDir, style: const TextStyle(fontSize: 12)),
            trailing: OutlinedButton(
              onPressed: () async {
                // ignore: deprecated_member_use
                final dir = await FilePicker.getDirectoryPath(dialogTitle: '选择默认下载目录');
                if (dir != null) widget.state.setDefaultDownloadDir(dir);
              },
              child: const Text('更改'),
            ),
          ),
        ),
        const SizedBox(height: 12),
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text('个人分享主页链接（/u/<public_profile_token>）', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600)),
                const SizedBox(height: 6),
                const Text('仅展示明确标记公开、未加密、非单独分享且未绑定有密码域的活跃条目。', style: TextStyle(fontSize: 12, color: Colors.grey)),
                const SizedBox(height: 8),
                if (st == null || st.servers.isEmpty)
                  const Text('请先添加至少一个服务端', style: TextStyle(fontSize: 12))
                else
                  for (final s in st.servers)
                    ListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.name),
                      subtitle: SelectableText('${s.baseUrl}/u/${st.publicProfileToken}', style: const TextStyle(fontSize: 12)),
                      trailing: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          IconButton(
                            tooltip: '复制',
                            icon: const Icon(Icons.copy),
                            onPressed: () {
                              Clipboard.setData(ClipboardData(text: '${s.baseUrl}/u/${st.publicProfileToken}'));
                              ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('已复制个人主页链接')));
                            },
                          ),
                          IconButton(
                            tooltip: '二维码',
                            icon: const Icon(Icons.qr_code),
                            onPressed: () {
                              final url = '${s.baseUrl}/u/${st.publicProfileToken}';
                              showDialog<void>(
                                context: context,
                                builder: (_) => AlertDialog(
                                  title: Text('${s.name} 个人主页二维码'),
                                  content: SizedBox(
                                    width: 220,
                                    height: 220,
                                    child: QrImageView(data: url, backgroundColor: Colors.white),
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
            ),
          ),
        ),
        const SizedBox(height: 12),
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text('服务端管理', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600)),
                const SizedBox(height: 8),
                if (st == null || st.servers.isEmpty)
                  const Text('暂无已配置服务端', style: TextStyle(fontSize: 12, color: Colors.grey))
                else
                  for (final s in st.servers)
                    ListTile(
                      contentPadding: EdgeInsets.zero,
                      leading: Icon(Icons.dns, color: s.connected ? Colors.green : Colors.grey),
                      title: Text('${s.name} [${s.capabilities.relayEnabled ? '中转开' : '仅P2P'}]'),
                      subtitle: Text(s.baseUrl, style: const TextStyle(fontSize: 12)),
                      trailing: IconButton(
                        tooltip: '删除服务端',
                        icon: const Icon(Icons.delete_outline),
                        onPressed: () async {
                          await widget.state.api?.removeServer(s.serverId);
                          await widget.state.refreshAll();
                        },
                      ),
                    ),
              ],
            ),
          ),
        ),
        if (Platform.isWindows || Platform.isLinux) ...[
          const SizedBox(height: 12),
          Card(
            child: ListTile(
              title: const Text('注册 multishare:// 系统深链协议'),
              subtitle: Text(
                Platform.isWindows
                    ? '写入 HKCU\\Software\\Classes\\multishare，使浏览器按钮可一键唤起本应用'
                    : '写入 ~/.local/share/applications/multi-share.desktop 并执行 xdg-mime 注册协议',
                style: const TextStyle(fontSize: 12),
              ),
              trailing: FilledButton.tonal(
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
            ),
          ),
        ],
      ],
    );
  }
}
