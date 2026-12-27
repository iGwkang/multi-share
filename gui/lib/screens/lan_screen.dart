import 'package:flutter/material.dart';

import '../state/app_state.dart';

/// 局域网直连页：默认同域 mDNS 匿名加速 + 显式开启局域网零服务器直连模式 + 发现设备列表。
class LanScreen extends StatefulWidget {
  final AppState state;

  const LanScreen({super.key, required this.state});

  @override
  State<LanScreen> createState() => _LanScreenState();
}

class _LanScreenState extends State<LanScreen> {
  final _pinCtrl = TextEditingController();
  bool _busy = false;
  bool _scanning = false;
  int? _port;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _scan());
  }

  @override
  void dispose() {
    _pinCtrl.dispose();
    super.dispose();
  }

  Future<void> _scan() async {
    setState(() => _scanning = true);
    try {
      await widget.state.refreshLanPeers();
      if (mounted && widget.state.lanPort > 0) {
        setState(() => _port = widget.state.lanPort);
      }
    } finally {
      if (mounted) setState(() => _scanning = false);
    }
  }

  Future<void> _toggle(bool enable) async {
    setState(() => _busy = true);
    try {
      final port = await widget.state.api?.toggleLanOpenMode(
        enable: enable,
        pin: enable ? _pinCtrl.text.trim() : '',
      );
      setState(() => _port = port);
      await widget.state.refreshAll();
      await _scan();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('切换失败：$e')));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final open = widget.state.status?.lanOpen ?? false;
    final peers = widget.state.lanPeers;
    final listenPort = _port ?? widget.state.lanPort;

    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text('默认模式：同域已认证节点加速', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600)),
                const SizedBox(height: 6),
                const Text(
                  'mDNS 仅广播匿名轮换 nonce（每 5 分钟轮换）与域标签摘要（HMAC-SHA256），不暴露明文域名、设备昵称或分享清单；下载时优先尝试同域 LAN TLS 直连（256 KiB 大分片）再降级 WebRTC/中转。',
                  style: TextStyle(fontSize: 13, color: Colors.grey),
                ),
                if (listenPort > 0) ...[
                  const SizedBox(height: 8),
                  Text('本机局域网 TLS 监听端口：$listenPort', style: const TextStyle(fontSize: 12, color: Colors.green)),
                ],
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
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('局域网零服务器直连模式'),
                  subtitle: const Text('显式开启后，在同局域网下无需自部署服务端即可互相发现与传文件（公共 Wi-Fi 请谨慎开启）。'),
                  value: open,
                  onChanged: _busy ? null : _toggle,
                ),
                const SizedBox(height: 8),
                TextField(
                  controller: _pinCtrl,
                  decoration: const InputDecoration(
                    labelText: '可选 6 位配对确认码（留空不校验）',
                    border: OutlineInputBorder(),
                    isDense: true,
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
                Row(
                  children: [
                    const Text('局域网已发现设备', style: TextStyle(fontSize: 16, fontWeight: FontWeight.w600)),
                    const Spacer(),
                    OutlinedButton.icon(
                      onPressed: _scanning ? null : _scan,
                      icon: const Icon(Icons.radar, size: 16),
                      label: Text(_scanning ? '扫描中…' : '扫描设备'),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                if (peers.isEmpty)
                  const Text('暂未扫描到同域加速节点或局域网零服务器设备。', style: TextStyle(fontSize: 12, color: Colors.grey))
                else
                  for (final p in peers)
                    ListTile(
                      contentPadding: EdgeInsets.zero,
                      leading: Icon(p.matchedDomain ? Icons.verified_user : Icons.wifi_tethering, color: Colors.green),
                      title: Text(p.nickname.isNotEmpty ? p.nickname : '${p.host}:${p.port}'),
                      subtitle: Text(
                        '${p.host}:${p.port} · ${p.matchedDomain ? '同域匿名加速节点' : '零服务器直连节点'}',
                        style: const TextStyle(fontSize: 12),
                      ),
                    ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}
