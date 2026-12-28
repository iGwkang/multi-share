import 'package:flutter/material.dart';

import '../models/models.dart';
import '../state/app_state.dart';
import '../theme/app_theme.dart';
import '../widgets/ui_kit.dart';

/// 传输队列页：展示任务进度、实时速率、实际链路徽标、暂停/断点续传/取消控制及错误原因。
class TransfersScreen extends StatelessWidget {
  final AppState state;

  const TransfersScreen({super.key, required this.state});

  Future<void> _control(BuildContext context, String taskId, String action) async {
    try {
      await state.api?.controlTransfer(taskId, action);
      await state.refreshAll();
    } catch (e) {
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('操作失败：$e')));
    }
  }

  Future<void> _remove(BuildContext context, TransferTask t) async {
    var deleteFile = false;
    if (t.hasPartFile) {
      final res = await showConfirmRemoveTransferDialog(
        context,
        t.title,
        savePath: t.savePath,
      );
      if (!res.confirmed) return;
      deleteFile = res.deleteFile;
    }
    try {
      await state.api?.deleteTransfer(t.taskId, deleteFile: deleteFile);
      await state.refreshAll();
    } catch (e) {
      if (!context.mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('移除失败：$e')));
    }
  }

  String _statusLabel(String status) {
    switch (status) {
      case 'running':
        return '传输中';
      case 'connecting':
        return '正在连接';
      case 'paused':
        return '已暂停';
      case 'completed':
        return '已完成';
      case 'failed':
        return '传输失败';
      case 'cancelled':
        return '已取消';
      default:
        return status;
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = AppColors.of(context);
    final textTheme = Theme.of(context).textTheme;
    final tasks = state.transfers;
    final runningCount = tasks.where((t) => t.status == 'running' || t.status == 'connecting').length;
    final completedCount = tasks.where((t) => t.status == 'completed').length;

    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 22, 24, 20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          PageHeader(
            title: '传输队列',
            subtitle: '实时查看上传与下载进度、当前传输链路并支持断点续传',
            trailing: tasks.isNotEmpty
                ? Wrap(
                    spacing: 8,
                    children: [
                      if (runningCount > 0)
                        StatusPill(label: '进行中 $runningCount', tone: PillTone.info, showDot: true),
                      StatusPill(label: '已完成 $completedCount', tone: PillTone.success),
                    ],
                  )
                : null,
          ),
          Expanded(
            child: tasks.isEmpty
                ? const EmptyStateView(
                    icon: Icons.swap_vert_circle_outlined,
                    title: '暂无传输任务',
                    description: '当你开始下载或向其他节点发送文件时，这里会实时展示链路方式、进度与速率。',
                  )
                : ListView.separated(
                    itemCount: tasks.length,
                    separatorBuilder: (_, _) => const SizedBox(height: 12),
                    itemBuilder: (ctx, i) {
                      final t = tasks[i];
                      final progress = t.totalBytes > 0 ? (t.transferredBytes / t.totalBytes).clamp(0.0, 1.0) : 0.0;
                      final displayProgress = t.status == 'completed' ? 1.0 : progress;
                      final pct = (displayProgress * 100).round();
                      final isFailed = t.status == 'failed';
                      final isCompleted = t.status == 'completed';
                      final isPaused = t.status == 'paused';
                      final isRunning = t.status == 'running' || t.status == 'connecting';
                      final isResumable = isPaused || isFailed;
                      final speedText = (isRunning && t.speedBps > 0) ? ' · ${formatBytes(t.speedBps)}/s' : '';

                      final (stateIcon, stateColor, stateBg) = isFailed
                          ? (Icons.error_outline_rounded, c.dangerText, c.dangerSoft)
                          : isCompleted
                              ? (Icons.check_circle_outline_rounded, c.successText, c.successSoft)
                              : isPaused
                                  ? (Icons.pause_circle_outline_rounded, c.warningText, c.warningSoft)
                                  : (Icons.downloading_rounded, c.accent, c.accent.withValues(alpha: 0.14));

                      return SectionCard(
                        padding: const EdgeInsets.all(16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Row(
                              children: [
                                Container(
                                  width: 38,
                                  height: 38,
                                  decoration: BoxDecoration(
                                    color: stateBg,
                                    borderRadius: BorderRadius.circular(10),
                                  ),
                                  alignment: Alignment.center,
                                  child: Icon(stateIcon, color: stateColor, size: 21),
                                ),
                                const SizedBox(width: 12),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment: CrossAxisAlignment.start,
                                    children: [
                                      Text(
                                        t.title,
                                        style: textTheme.titleSmall,
                                        maxLines: 1,
                                        overflow: TextOverflow.ellipsis,
                                      ),
                                      if (t.savePath.isNotEmpty)
                                        Text(
                                          t.savePath,
                                          style: textTheme.labelSmall?.copyWith(color: c.textMuted),
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                        ),
                                    ],
                                  ),
                                ),
                                const SizedBox(width: 8),
                                if (t.transportMode.isNotEmpty)
                                  StatusPill(
                                    label: transportLabel(t.transportMode),
                                    tone: transportTone(t.transportMode),
                                  ),
                                const SizedBox(width: 4),
                                if (isRunning)
                                  IconButton(
                                    tooltip: '暂停（保留断点）',
                                    icon: const Icon(Icons.pause, size: 19),
                                    onPressed: () => _control(context, t.taskId, 'pause'),
                                  ),
                                if (isResumable)
                                  IconButton(
                                    tooltip: '断点续传 / 重试',
                                    icon: const Icon(Icons.play_arrow, size: 19),
                                    onPressed: () => _control(context, t.taskId, 'resume'),
                                  ),
                                if (isRunning)
                                  IconButton(
                                    tooltip: '取消并清理临时文件',
                                    icon: const Icon(Icons.stop, size: 19),
                                    onPressed: () => _control(context, t.taskId, 'cancel'),
                                  ),
                                if (!isRunning)
                                  IconButton(
                                    tooltip: '移除记录',
                                    icon: const Icon(Icons.close, size: 19),
                                    onPressed: () => _remove(context, t),
                                  ),
                              ],
                            ),
                            const SizedBox(height: 12),
                            ClipRRect(
                              borderRadius: BorderRadius.circular(999),
                              child: LinearProgressIndicator(
                                minHeight: 6,
                                value: displayProgress,
                                backgroundColor: c.surfaceRecessed,
                                valueColor: AlwaysStoppedAnimation<Color>(stateColor),
                              ),
                            ),
                            const SizedBox(height: 8),
                            Row(
                              children: [
                                Expanded(
                                  child: Text(
                                    '${formatBytes(t.transferredBytes)} / ${formatBytes(t.totalBytes)} · ${_statusLabel(t.status)}$speedText',
                                    style: AppTypography.tabular(
                                      textTheme.bodySmall!.copyWith(color: c.textSecondary),
                                    ),
                                  ),
                                ),
                                Text(
                                  '$pct%',
                                  style: AppTypography.tabular(
                                    textTheme.labelMedium!.copyWith(
                                      color: stateColor,
                                      fontWeight: FontWeight.w600,
                                    ),
                                  ),
                                ),
                              ],
                            ),
                            if (isFailed && t.errorMessage.isNotEmpty) ...[
                              const SizedBox(height: 10),
                              Container(
                                width: double.infinity,
                                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                                decoration: BoxDecoration(
                                  color: c.dangerSoft,
                                  borderRadius: BorderRadius.circular(8),
                                  border: Border.all(color: c.danger.withValues(alpha: 0.35)),
                                ),
                                child: Text(
                                  '错误 [${t.errorCode}]: ${t.errorMessage}',
                                  style: textTheme.bodySmall?.copyWith(color: c.dangerText),
                                ),
                              ),
                            ],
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
