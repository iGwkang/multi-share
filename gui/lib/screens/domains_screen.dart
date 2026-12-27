import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';

/// 域与发现页：展示服务端（含转发能力徽标）、已加入域、在线节点与可见分享。
class DomainsScreen extends StatefulWidget {
  final AppState state;
  final void Function(String url) onOpenShareUrl;

  const DomainsScreen({
    super.key,
    required this.state,
    required this.onOpenShareUrl,
  });

  @override
  State<DomainsScreen> createState() => _DomainsScreenState();
}

class _DomainsScreenState extends State<DomainsScreen> {
  String _keyword = '';
  String _kindFilter = 'all';

  Future<void> _showAddServerDialog() async {
    final urlCtrl = TextEditingController();
    final nameCtrl = TextEditingController();
    final tokenCtrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('添加自部署服务端'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: urlCtrl,
              decoration: const InputDecoration(labelText: '服务端地址（如 https://share.example.com）', border: OutlineInputBorder()),
            ),
            const SizedBox(height: 10),
            TextField(
              controller: nameCtrl,
              decoration: const InputDecoration(labelText: '别名（可选）', border: OutlineInputBorder()),
            ),
            const SizedBox(height: 10),
            TextField(
              controller: tokenCtrl,
              decoration: const InputDecoration(labelText: '接入密钥 X-Server-Token（可选）', border: OutlineInputBorder()),
            ),
          ],
        ),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.of(ctx).pop(true), child: const Text('添加')),
        ],
      ),
    );
    if (ok == true && urlCtrl.text.trim().isNotEmpty) {
      try {
        await widget.state.api?.addServer(
          url: urlCtrl.text.trim(),
          name: nameCtrl.text.trim(),
          token: tokenCtrl.text.trim(),
        );
        await widget.state.refreshAll();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('添加失败：$e')));
      }
    }
    urlCtrl.dispose();
    nameCtrl.dispose();
    tokenCtrl.dispose();
  }

  Future<void> _showJoinDomainDialog() async {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    if (servers.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('请先添加一个服务端')));
      return;
    }
    var selectedServer = servers.first.serverId;
    final domCtrl = TextEditingController();
    final pwdCtrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setLocal) => AlertDialog(
          title: const Text('加入或创建域'),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              DropdownButtonFormField<String>(
                initialValue: selectedServer,
                decoration: const InputDecoration(labelText: '目标服务端', border: OutlineInputBorder()),
                items: servers
                    .map((s) => DropdownMenuItem(value: s.serverId, child: Text('${s.name} (${s.baseUrl})')))
                    .toList(),
                onChanged: (v) => setLocal(() => selectedServer = v ?? selectedServer),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: domCtrl,
                decoration: const InputDecoration(labelText: '域名称', border: OutlineInputBorder()),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: pwdCtrl,
                obscureText: true,
                decoration: const InputDecoration(
                  labelText: '域密码（留空表示无密码域）',
                  border: OutlineInputBorder(),
                ),
              ),
            ],
          ),
          actions: [
            TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('取消')),
            FilledButton(onPressed: () => Navigator.of(ctx).pop(true), child: const Text('加入')),
          ],
        ),
      ),
    );
    if (ok == true && domCtrl.text.trim().isNotEmpty) {
      try {
        await widget.state.api?.joinDomain(
          server: selectedServer,
          domain: domCtrl.text.trim(),
          password: pwdCtrl.text,
        );
        await widget.state.refreshAll();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('加入失败：$e')));
      }
    }
    domCtrl.dispose();
    pwdCtrl.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final servers = widget.state.status?.servers ?? const <ServerStatus>[];
    final domains = widget.state.domains;

    return Padding(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            spacing: 8,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              FilledButton.tonalIcon(
                onPressed: _showAddServerDialog,
                icon: const Icon(Icons.dns),
                label: const Text('添加服务端'),
              ),
              FilledButton.tonalIcon(
                onPressed: _showJoinDomainDialog,
                icon: const Icon(Icons.group_add),
                label: const Text('加入域'),
              ),
              SizedBox(
                width: 220,
                child: TextField(
                  decoration: const InputDecoration(
                    hintText: '搜索域内分享标题…',
                    prefixIcon: Icon(Icons.search),
                    border: OutlineInputBorder(),
                    isDense: true,
                  ),
                  onChanged: (v) => setState(() => _keyword = v.trim().toLowerCase()),
                ),
              ),
              DropdownButton<String>(
                value: _kindFilter,
                items: const [
                  DropdownMenuItem(value: 'all', child: Text('全部类型')),
                  DropdownMenuItem(value: 'file', child: Text('文件')),
                  DropdownMenuItem(value: 'folder', child: Text('文件夹')),
                  DropdownMenuItem(value: 'text', child: Text('纯文本')),
                ],
                onChanged: (v) => setState(() => _kindFilter = v ?? 'all'),
              ),
            ],
          ),
          const SizedBox(height: 12),
          if (servers.isNotEmpty)
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: servers.map((s) {
                final relayBadge = s.capabilities.relayEnabled ? '中转开' : '仅P2P';
                return Chip(
                  avatar: Icon(
                    Icons.circle,
                    size: 12,
                    color: s.connected ? Colors.green : Colors.grey,
                  ),
                  label: Text('${s.name} [$relayBadge]'),
                );
              }).toList(),
            ),
          const SizedBox(height: 12),
          Expanded(
            child: domains.isEmpty
                ? const Center(
                    child: Text('尚未加入任何域，请点击上方「添加服务端」与「加入域」开始。'),
                  )
                : ListView.builder(
                    itemCount: domains.length,
                    itemBuilder: (ctx, i) {
                      final d = domains[i];
                      final filteredShares = d.shares.where((sh) {
                        if (_kindFilter != 'all' && sh.kind != _kindFilter) return false;
                        if (_keyword.isNotEmpty && !sh.title.toLowerCase().contains(_keyword)) {
                          return false;
                        }
                        return true;
                      }).toList();
                      return Card(
                        margin: const EdgeInsets.only(bottom: 12),
                        child: ExpansionTile(
                          initiallyExpanded: true,
                          title: Text('${d.serverName} / ${d.domainName}${d.hasPassword ? ' 🔒' : ''}'),
                          subtitle: Text('在线节点：${d.peers.length} · 可见分享：${filteredShares.length}'),
                          trailing: IconButton(
                            tooltip: '退出域',
                            icon: const Icon(Icons.logout),
                            onPressed: () async {
                              await widget.state.api?.leaveDomain(
                                server: d.serverId,
                                domain: d.domainName,
                              );
                              await widget.state.refreshAll();
                            },
                          ),
                          children: [
                            if (d.peers.isNotEmpty)
                              Padding(
                                padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
                                child: Wrap(
                                  spacing: 6,
                                  children: d.peers
                                      .map((p) => Chip(label: Text('${p.nickname} (${p.platform})', style: const TextStyle(fontSize: 11))))
                                      .toList(),
                                ),
                              ),
                            if (filteredShares.isEmpty)
                              const Padding(
                                padding: EdgeInsets.all(16),
                                child: Text('当前域暂无符合条件的分享', style: TextStyle(color: Colors.grey)),
                              )
                            else
                              for (final sh in filteredShares)
                                ListTile(
                                  leading: Icon(sh.kind == 'text' ? Icons.notes : (sh.kind == 'folder' ? Icons.folder : Icons.insert_drive_file)),
                                  title: Text(sh.e2eeEnabled && sh.title.isEmpty ? '加密分享（E2EE）' : sh.title),
                                  subtitle: Text(
                                    '发布者：${sh.nickname} · ${formatBytes(sh.totalSize)} · ${sh.publisherOnline ? '在线' : (sh.textCached ? '文本已暂存' : '离线')}',
                                  ),
                                  trailing: FilledButton.tonal(
                                    onPressed: () => widget.onOpenShareUrl(sh.shareBaseUrl),
                                    child: const Text('预览/下载'),
                                  ),
                                ),
                          ],
                        ),
                      );
                    },
                  ),
          ),
        ],
      ),
    );
  }
}
