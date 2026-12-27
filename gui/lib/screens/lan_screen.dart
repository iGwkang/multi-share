import 'package:flutter/material.dart';

import '../state/app_state.dart';

/// 局域网直连页：默认同域 mDNS 匿名加速 + 显式开启局域网零服务器直连模式。
class LanScreen extends StatefulWidget {
  final AppState state;

  const LanScreen({super.key, required this.state});

  @override
  State<LanScreen> createState() => _LanScreenState();
}

class _LanScreenState extends State<LanScreen> {
  final _pinCtrl = TextEditingController();
  bool _busy = false;
  int? _port;

  @override
  void dispose() {
    _pinCtrl.dispose();
    super.dispose();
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
                  'mDNS 仅广播匿名轮换 nonce 与域标签摘要（HMAC-SHA256），不暴露明文域名、设备昵称或分享清单；命中后经自签名 TLS 与 Ed25519 互验再直连加速。',
                  style: TextStyle(fontSize: 13, color: Colors.grey),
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
                if (_port != null && open) ...[
                  const SizedBox(height: 8),
                  Text('当前零服务器监听端口：$_port', style: const TextStyle(fontSize: 12, color: Colors.green)),
                ],
              ],
            ),
          ),
        ),
      ],
    );
  }
}
