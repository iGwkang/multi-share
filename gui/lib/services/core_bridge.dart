import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:path_provider/path_provider.dart';

class CoreHandshake {
  final int port;
  final String token;
  final String version;

  const CoreHandshake({
    required this.port,
    required this.token,
    required this.version,
  });

  factory CoreHandshake.fromJson(Map<String, dynamic> j) => CoreHandshake(
        port: (j['port'] as num).toInt(),
        token: j['token'] as String,
        version: (j['version'] ?? '') as String,
      );
}

/// 跨平台核心桥接层：
/// - 桌面端（Windows / macOS / Linux）：拉起受管 mshare-core 子进程并读取 stdout 首行 JSON 握手。
/// - 移动端（Android / iOS）：通过 MethodChannel("com.multishare/native") 启动 gomobile 内嵌核心。
class CoreBridge {
  static const MethodChannel _nativeChannel = MethodChannel('com.multishare/native');

  Process? _desktopProc;
  CoreHandshake? _handshake;

  CoreHandshake? get handshake => _handshake;

  Future<String> _resolveDataDir() async {
    final dir = await getApplicationSupportDirectory();
    final roleDir = Directory('${dir.path}${Platform.pathSeparator}gui');
    if (!await roleDir.exists()) {
      await roleDir.create(recursive: true);
    }
    return roleDir.path;
  }

  String _findCoreBinary() {
    final envBin = Platform.environment['MSHARE_CORE_BIN'];
    if (envBin != null && envBin.isNotEmpty && File(envBin).existsSync()) {
      return envBin;
    }
    final exeName = Platform.isWindows ? 'mshare-core.exe' : 'mshare-core';
    final appDir = File(Platform.resolvedExecutable).parent.path;
    final candidates = [
      '$appDir${Platform.pathSeparator}$exeName',
      '$appDir${Platform.pathSeparator}data${Platform.pathSeparator}$exeName',
      '${Directory.current.path}${Platform.pathSeparator}..${Platform.pathSeparator}bin${Platform.pathSeparator}$exeName',
      '${Directory.current.path}${Platform.pathSeparator}bin${Platform.pathSeparator}$exeName',
      exeName,
    ];
    for (final c in candidates) {
      if (File(c).existsSync()) return c;
    }
    return exeName;
  }

  Future<CoreHandshake> start() async {
    final dataDir = await _resolveDataDir();
    if (Platform.isAndroid || Platform.isIOS) {
      final raw = await _nativeChannel.invokeMethod<String>('startMobileCore', {
        'dataDir': dataDir,
        'configJson': jsonEncode({
          'platform': Platform.isAndroid ? 'android' : 'ios',
        }),
      });
      if (raw == null || raw.isEmpty) {
        throw StateError('移动端核心启动返回为空');
      }
      _handshake = CoreHandshake.fromJson(jsonDecode(raw) as Map<String, dynamic>);
      return _handshake!;
    }

    final bin = _findCoreBinary();
    final proc = await Process.start(
      bin,
      ['--data-dir', dataDir, '--parent-pid', '$pid'],
      runInShell: false,
    );
    _desktopProc = proc;

    final completer = Completer<CoreHandshake>();
    proc.stdout.transform(utf8.decoder).transform(const LineSplitter()).listen(
      (line) {
        if (!completer.isCompleted && line.trim().startsWith('{')) {
          try {
            final hs = CoreHandshake.fromJson(jsonDecode(line) as Map<String, dynamic>);
            completer.complete(hs);
          } catch (e) {
            completer.completeError(e);
          }
        }
      },
      onError: (e) {
        if (!completer.isCompleted) completer.completeError(e);
      },
      onDone: () {
        if (!completer.isCompleted) {
          completer.completeError(StateError('mshare-core 进程在握手完成前已退出'));
        }
      },
    );
    _handshake = await completer.future.timeout(const Duration(seconds: 12));
    return _handshake!;
  }

  Future<void> stop() async {
    if (Platform.isAndroid || Platform.isIOS) {
      try {
        await _nativeChannel.invokeMethod('stopMobileCore');
      } catch (_) {}
      return;
    }
    final p = _desktopProc;
    _desktopProc = null;
    if (p != null) {
      try {
        p.stdin.close();
      } catch (_) {}
      await p.exitCode.timeout(
        const Duration(seconds: 3),
        onTimeout: () {
          p.kill();
          return -1;
        },
      );
    }
  }
}
