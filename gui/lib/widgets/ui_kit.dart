import 'package:flutter/material.dart';

import '../theme/app_theme.dart';

/// 语义胶囊色阶。
enum PillTone { neutral, info, success, warning, danger, e2ee }

/// 应用品牌图标组件（带资源加载兜底，便于独立 Widget 测试稳定渲染）。
class AppBrandIcon extends StatelessWidget {
  final double size;

  const AppBrandIcon({super.key, this.size = 32});

  @override
  Widget build(BuildContext context) {
    return ClipRRect(
      borderRadius: BorderRadius.circular(size * 0.24),
      child: Image.asset(
        'assets/app_icon.png',
        width: size,
        height: size,
        fit: BoxFit.cover,
        filterQuality: FilterQuality.medium,
        errorBuilder: (_, _, _) => Container(
          width: size,
          height: size,
          decoration: BoxDecoration(
            gradient: const LinearGradient(
              begin: Alignment.topLeft,
              end: Alignment.bottomRight,
              colors: [Color(0xFF13203A), Color(0xFF0A1224)],
            ),
            borderRadius: BorderRadius.circular(size * 0.24),
            border: Border.all(color: const Color(0x5538BDF8)),
          ),
          alignment: Alignment.center,
          child: Icon(Icons.hub, size: size * 0.56, color: const Color(0xFF38BDF8)),
        ),
      ),
    );
  }
}

/// 语义状态徽标胶囊，统一替代零散的原生 Material Chip。
class StatusPill extends StatelessWidget {
  final String label;
  final PillTone tone;
  final IconData? icon;
  final bool showDot;
  final bool truncate;

  const StatusPill({
    super.key,
    required this.label,
    this.tone = PillTone.neutral,
    this.icon,
    this.showDot = false,
    this.truncate = false,
  });

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final (bg, fg, border) = switch (tone) {
      PillTone.success => (c.successSoft, c.successText, c.success.withValues(alpha: 0.28)),
      PillTone.warning => (c.warningSoft, c.warningText, c.warning.withValues(alpha: 0.28)),
      PillTone.danger => (c.dangerSoft, c.dangerText, c.danger.withValues(alpha: 0.28)),
      PillTone.e2ee => (c.e2eeSoft, c.e2eeText, c.e2ee.withValues(alpha: 0.30)),
      PillTone.info => (c.accent.withValues(alpha: 0.14), c.accent, c.accent.withValues(alpha: 0.28)),
      PillTone.neutral => (c.surfaceRecessed, c.textSecondary, c.border),
    };

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 3.5),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(999),
        border: Border.all(color: border),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (showDot) ...[
            Container(
              width: 6,
              height: 6,
              decoration: BoxDecoration(color: fg, shape: BoxShape.circle),
            ),
            const SizedBox(width: 6),
          ],
          if (icon != null) ...[
            Icon(icon, size: 13, color: fg),
            const SizedBox(width: 4),
          ],
          if (truncate)
            Flexible(
              child: Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: Theme.of(context).textTheme.labelSmall?.copyWith(
                      color: fg,
                      fontWeight: FontWeight.w500,
                    ),
              ),
            )
          else
            Text(
              label,
              style: Theme.of(context).textTheme.labelSmall?.copyWith(
                    color: fg,
                    fontWeight: FontWeight.w500,
                  ),
            ),
        ],
      ),
    );
  }
}

/// 统一页面顶部标题栏。
class PageHeader extends StatelessWidget {
  final String title;
  final String subtitle;
  final Widget? trailing;

  const PageHeader({
    super.key,
    required this.title,
    required this.subtitle,
    this.trailing,
  });

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.only(bottom: 18),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final compact = constraints.maxWidth < 600;
          final titleCol = Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(title, style: textTheme.headlineMedium),
              const SizedBox(height: 3),
              Text(subtitle, style: textTheme.bodySmall?.copyWith(color: c.textSecondary)),
            ],
          );
          if (trailing == null) return titleCol;
          if (compact) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                titleCol,
                const SizedBox(height: 12),
                trailing!,
              ],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              Expanded(child: titleCol),
              const SizedBox(width: 16),
              trailing!,
            ],
          );
        },
      ),
    );
  }
}

/// 文件 / 文件夹 / 纯文本 / 异常类型的统一着色图标方块。
class FileKindBadge extends StatelessWidget {
  final String kind;
  final bool isError;
  final double size;

  const FileKindBadge({
    super.key,
    required this.kind,
    this.isError = false,
    this.size = 40,
  });

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final (icon, bg, fg) = isError
        ? (Icons.error_outline_rounded, c.dangerSoft, c.dangerText)
        : switch (kind) {
            'text' => (Icons.notes_rounded, c.e2eeSoft, c.e2eeText),
            'folder' => (Icons.folder_rounded, c.warningSoft, c.warningText),
            'multi_file' => (Icons.file_copy_rounded, c.accent.withValues(alpha: 0.14), c.accent),
            _ => (Icons.insert_drive_file_rounded, c.accent.withValues(alpha: 0.14), c.accent),
          };
    return Container(
      width: size,
      height: size,
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: fg.withValues(alpha: 0.22)),
      ),
      alignment: Alignment.center,
      child: Icon(icon, size: size * 0.52, color: fg),
    );
  }
}

/// 统一的分区块卡片容器。
class SectionCard extends StatelessWidget {
  final Widget child;
  final EdgeInsetsGeometry padding;

  const SectionCard({
    super.key,
    required this.child,
    this.padding = const EdgeInsets.all(18),
  });

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    return Material(
      color: c.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: BorderSide(color: c.border),
      ),
      clipBehavior: Clip.antiAlias,
      child: Padding(
        padding: padding,
        child: child,
      ),
    );
  }
}

/// 友好的空状态引导视图。
class EmptyStateView extends StatelessWidget {
  final IconData icon;
  final String title;
  final String description;
  final Widget? action;

  const EmptyStateView({
    super.key,
    required this.icon,
    required this.title,
    required this.description,
    this.action,
  });

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    return Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 420),
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Container(
                width: 56,
                height: 56,
                decoration: BoxDecoration(
                  color: c.surfaceElevated,
                  borderRadius: BorderRadius.circular(16),
                  border: Border.all(color: c.border),
                ),
                alignment: Alignment.center,
                child: Icon(icon, size: 28, color: c.accent),
              ),
              const SizedBox(height: 16),
              Text(title, style: textTheme.titleMedium, textAlign: TextAlign.center),
              const SizedBox(height: 6),
              Text(
                description,
                style: textTheme.bodySmall?.copyWith(color: c.textSecondary, height: 1.55),
                textAlign: TextAlign.center,
              ),
              if (action != null) ...[
                const SizedBox(height: 18),
                action!,
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// 传输方式对应的语义色阶。
PillTone transportTone(String mode) {
  switch (mode) {
    case 'lan':
    case 'direct_tcp':
    case 'quic':
      return PillTone.success;
    case 'webrtc':
      return PillTone.info;
    case 'relay':
      return PillTone.warning;
    case 'text_cache':
      return PillTone.e2ee;
    default:
      return PillTone.neutral;
  }
}

/// 平台图标映射。
IconData platformIcon(String platform) {
  final p = platform.toLowerCase();
  if (p.contains('win')) return Icons.desktop_windows_rounded;
  if (p.contains('mac') || p.contains('darwin')) return Icons.laptop_mac_rounded;
  if (p.contains('linux')) return Icons.terminal_rounded;
  if (p.contains('android')) return Icons.phone_android_rounded;
  if (p.contains('ios')) return Icons.phone_iphone_rounded;
  return Icons.devices_rounded;
}

/// 弹出移除服务端确认框（域与发现页与设置页共用，确保文案与交互一致）。
/// 默认保留仅关联该服务端的本地分享记录（标记为「未发布」便于迁移），可选勾选同步删除。
Future<({bool confirmed, bool deleteOrphanShares})> showConfirmRemoveServerDialog(
  BuildContext context,
  String serverName, {
  int orphanShareCount = 0,
}) async {
  var deleteOrphans = false;
  final ok = await showDialog<bool>(
    context: context,
    builder: (dctx) => StatefulBuilder(
      builder: (dctx, setLocal) {
        final c = AppColors.of(dctx);
        final textTheme = Theme.of(dctx).textTheme;
        return AlertDialog(
          title: const Text('移除服务端'),
          content: SizedBox(
            width: 440,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('确定移除服务端「$serverName」吗？移除后该服务端上的域连接将被断开。'),
                if (orphanShareCount > 0) ...[
                  const SizedBox(height: 12),
                  Container(
                    width: double.infinity,
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: c.warningSoft,
                      borderRadius: BorderRadius.circular(10),
                      border: Border.all(color: c.warning.withValues(alpha: 0.4)),
                    ),
                    child: Text(
                      '有 $orphanShareCount 条本地分享仅发布在该服务端上。默认会保留本地记录并标记为「未发布」，方便后续一键迁移到新服务端。',
                      style: textTheme.bodySmall?.copyWith(color: c.warningText),
                    ),
                  ),
                  const SizedBox(height: 6),
                  CheckboxListTile(
                    key: const Key('checkbox_delete_orphan_shares'),
                    contentPadding: EdgeInsets.zero,
                    controlAffinity: ListTileControlAffinity.leading,
                    value: deleteOrphans,
                    onChanged: (v) => setLocal(() => deleteOrphans = v ?? false),
                    title: Text(
                      '同时删除这 $orphanShareCount 条仅关联该服务端的本地分享记录',
                      style: textTheme.bodySmall,
                    ),
                    subtitle: Text(
                      '不会删除本机原始文件；若原服务端仍在线将顺带撤回远端链接',
                      style: textTheme.labelSmall?.copyWith(color: c.textMuted),
                    ),
                  ),
                ],
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
            FilledButton(
              style: FilledButton.styleFrom(backgroundColor: c.danger),
              onPressed: () => Navigator.of(dctx).pop(true),
              child: const Text('确认移除'),
            ),
          ],
        );
      },
    ),
  );
  return (confirmed: ok == true, deleteOrphanShares: ok == true && deleteOrphans);
}

/// 弹出移除传输任务确认框（存在未完成 .part 文件时提示是否同步删除）。
Future<({bool confirmed, bool deleteFile})> showConfirmRemoveTransferDialog(
  BuildContext context,
  String title, {
  String savePath = '',
}) async {
  var deleteFile = true;
  final ok = await showDialog<bool>(
    context: context,
    builder: (dctx) => StatefulBuilder(
      builder: (dctx, setLocal) {
        final c = AppColors.of(dctx);
        final textTheme = Theme.of(dctx).textTheme;
        return AlertDialog(
          title: const Text('移除传输任务'),
          content: SizedBox(
            width: 440,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('确定移除「$title」的传输记录吗？'),
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: c.warningSoft,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: c.warning.withValues(alpha: 0.4)),
                  ),
                  child: Text(
                    '移除记录后将丢失断点位图。若保留本地未完成的 .part 文件，后续无法继续断点续传，下次重新下载时会覆盖该文件。',
                    style: textTheme.bodySmall?.copyWith(color: c.warningText),
                  ),
                ),
                const SizedBox(height: 6),
                CheckboxListTile(
                  key: const Key('checkbox_delete_part_file'),
                  contentPadding: EdgeInsets.zero,
                  controlAffinity: ListTileControlAffinity.leading,
                  value: deleteFile,
                  onChanged: (v) => setLocal(() => deleteFile = v ?? false),
                  title: Text(
                    '同时删除本地未完成文件 (.part)',
                    style: textTheme.bodySmall,
                  ),
                  subtitle: savePath.isNotEmpty
                      ? Text(
                          '$savePath.part',
                          style: textTheme.labelSmall?.copyWith(color: c.textMuted),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                        )
                      : null,
                ),
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.of(dctx).pop(false), child: const Text('取消')),
            FilledButton(
              style: FilledButton.styleFrom(backgroundColor: c.danger),
              onPressed: () => Navigator.of(dctx).pop(true),
              child: const Text('确认移除'),
            ),
          ],
        );
      },
    ),
  );
  return (confirmed: ok == true, deleteFile: ok == true && deleteFile);
}
