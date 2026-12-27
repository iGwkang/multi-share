import 'package:flutter/material.dart';

import '../state/app_state.dart';
import '../theme/app_theme.dart';
import '../widgets/ui_kit.dart';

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
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final open = widget.state.status?.lanOpen ?? false;
    final peers = widget.state.lanPeers;
    final listenPort = _port ?? widget.state.lanPort;

    final accelCard = SectionCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                width: 36,
                height: 36,
                decoration: BoxDecoration(
                  color: c.successSoft,
                  borderRadius: BorderRadius.circular(10),
                ),
                child: Icon(Icons.verified_user_outlined, color: c.successText, size: 20),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Text('默认模式：同域已认证节点加速', style: textTheme.titleMedium),
              ),
              const StatusPill(label: '默认启用', tone: PillTone.success, showDot: true),
            ],
          ),
          const SizedBox(height: 12),
          Text(
            'mDNS 仅广播匿名轮换 nonce（每 5 分钟轮换）与域标签摘要（HMAC-SHA256），不暴露明文域名、设备昵称或分享清单；下载时优先尝试同域 LAN TLS 直连（256 KiB 大分片）再降级 WebRTC / 中转。',
            style: textTheme.bodySmall?.copyWith(color: c.textSecondary, height: 1.58),
          ),
          if (listenPort > 0) ...[
            const SizedBox(height: 14),
            StatusPill(
              label: '本机局域网 TLS 监听端口：$listenPort',
              icon: Icons.lan_outlined,
              tone: PillTone.info,
            ),
          ],
        ],
      ),
    );

    final zeroServerCard = SectionCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                width: 36,
                height: 36,
                decoration: BoxDecoration(
                  color: open ? c.warningSoft : c.surfaceRecessed,
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(color: open ? c.warning.withValues(alpha: 0.35) : c.border),
                ),
                child: Icon(
                  Icons.wifi_tethering_rounded,
                  color: open ? c.warningText : c.textSecondary,
                  size: 20,
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('局域网零服务器直连模式', style: textTheme.titleMedium),
                    Text(
                      '同局域网无需自部署服务端即可互相发现与传文件',
                      style: textTheme.bodySmall?.copyWith(color: c.textSecondary),
                    ),
                  ],
                ),
              ),
              Switch(
                value: open,
                onChanged: _busy ? null : _toggle,
              ),
            ],
          ),
          const SizedBox(height: 14),
          TextField(
            controller: _pinCtrl,
            decoration: const InputDecoration(
              labelText: '可选 6 位配对确认码（留空不校验）',
              hintText: '例如 123456',
              prefixIcon: Icon(Icons.pin_outlined, size: 19),
            ),
          ),
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            decoration: BoxDecoration(
              color: c.warningSoft,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: c.warning.withValues(alpha: 0.28)),
            ),
            child: Row(
              children: [
                Icon(Icons.shield_outlined, size: 16, color: c.warningText),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    '公共 Wi-Fi 环境下请谨慎开启，或配合 6 位配对确认码使用。',
                    style: textTheme.labelSmall?.copyWith(color: c.warningText),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );

    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(24, 22, 24, 28),
      child: Align(
        alignment: Alignment.topLeft,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 980),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const PageHeader(
                title: '局域网直连',
                subtitle: '自动加速同域内网传输，并支持零服务器局域网设备互发现',
              ),
              LayoutBuilder(
                builder: (context, constraints) {
                  if (constraints.maxWidth >= 780) {
                    return Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Expanded(child: accelCard),
                        const SizedBox(width: 16),
                        Expanded(child: zeroServerCard),
                      ],
                    );
                  }
                  return Column(
                    children: [
                      accelCard,
                      const SizedBox(height: 14),
                      zeroServerCard,
                    ],
                  );
                },
              ),
              const SizedBox(height: 16),
              SectionCard(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text('局域网已发现设备', style: textTheme.titleMedium),
                        const SizedBox(width: 8),
                        StatusPill(label: '${peers.length} 台', tone: PillTone.neutral),
                        const Spacer(),
                        OutlinedButton.icon(
                          onPressed: _scanning ? null : _scan,
                          icon: _scanning
                              ? const SizedBox(
                                  width: 14,
                                  height: 14,
                                  child: CircularProgressIndicator(strokeWidth: 2),
                                )
                              : const Icon(Icons.radar_rounded, size: 17),
                          label: Text(_scanning ? '扫描中…' : '扫描设备'),
                        ),
                      ],
                    ),
                    const SizedBox(height: 14),
                    if (peers.isEmpty)
                      Padding(
                        padding: const EdgeInsets.symmetric(vertical: 20),
                        child: Center(
                          child: Text(
                            '暂未扫描到同域加速节点或局域网零服务器设备，点击右上角「扫描设备」重试。',
                            style: textTheme.bodySmall?.copyWith(color: c.textMuted),
                          ),
                        ),
                      )
                    else
                      Column(
                        children: [
                          for (var i = 0; i < peers.length; i++) ...[
                            if (i > 0) Divider(color: c.border),
                            Padding(
                              padding: const EdgeInsets.symmetric(vertical: 10),
                              child: Row(
                                children: [
                                  Container(
                                    width: 38,
                                    height: 38,
                                    decoration: BoxDecoration(
                                      color: peers[i].matchedDomain ? c.successSoft : c.accent.withValues(alpha: 0.14),
                                      borderRadius: BorderRadius.circular(10),
                                    ),
                                    child: Icon(
                                      peers[i].matchedDomain
                                          ? Icons.verified_user_rounded
                                          : Icons.wifi_tethering_rounded,
                                      size: 20,
                                      color: peers[i].matchedDomain ? c.successText : c.accent,
                                    ),
                                  ),
                                  const SizedBox(width: 12),
                                  Expanded(
                                    child: Column(
                                      crossAxisAlignment: CrossAxisAlignment.start,
                                      children: [
                                        Text(
                                          peers[i].nickname.isNotEmpty
                                              ? peers[i].nickname
                                              : '${peers[i].host}:${peers[i].port}',
                                          style: textTheme.titleSmall,
                                        ),
                                        const SizedBox(height: 2),
                                        Text(
                                          '${peers[i].host}:${peers[i].port}',
                                          style: AppTypography.mono(
                                            context,
                                            fontSize: 12,
                                            color: c.textSecondary,
                                          ),
                                        ),
                                      ],
                                    ),
                                  ),
                                  StatusPill(
                                    label: peers[i].matchedDomain ? '同域匿名加速' : '零服务器直连',
                                    tone: peers[i].matchedDomain ? PillTone.success : PillTone.info,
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
            ],
          ),
        ),
      ),
    );
  }
}
