package com.multishare.multi_share_gui

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.io.FileOutputStream

/**
 * Android 主 Activity：注册 MethodChannel 桥接 gomobile 核心、前台服务与系统 Share Sheet（含热启动与 content:// 落地）。
 */
class MainActivity : FlutterActivity() {
    private val channelName = "com.multishare/native"
    private var nativeChannel: MethodChannel? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        val ch = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, channelName)
        nativeChannel = ch
        ch.setMethodCallHandler { call, result ->
            when (call.method) {
                "startMobileCore" -> {
                    val dataDir = call.argument<String>("dataDir") ?: filesDir.absolutePath
                    val configJson = call.argument<String>("configJson") ?: "{}"
                    try {
                        val clazz = Class.forName("msharemobile.Msharemobile")
                        val method = clazz.getMethod("start", String::class.java, String::class.java)
                        val banner = method.invoke(null, dataDir, configJson) as String
                        result.success(banner)
                    } catch (e: ClassNotFoundException) {
                        result.error("MOBILE_CORE_MISSING", "尚未链接 msharecore.aar，请按 mobile/README.md 构建", null)
                    } catch (e: Exception) {
                        result.error("MOBILE_CORE_ERROR", e.message, null)
                    }
                }

                "stopMobileCore" -> {
                    try {
                        val clazz = Class.forName("msharemobile.Msharemobile")
                        val method = clazz.getMethod("stop")
                        method.invoke(null)
                        result.success(true)
                    } catch (_: Exception) {
                        result.success(false)
                    }
                }

                "startForegroundService" -> {
                    val title = call.argument<String>("title") ?: "multi-share 正在后台做种"
                    val text = call.argument<String>("text") ?: "保持活跃分享与传输连接"
                    val svc = Intent(this, ShareForegroundService::class.java).apply {
                        putExtra("title", title)
                        putExtra("text", text)
                    }
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                        startForegroundService(svc)
                    } else {
                        startService(svc)
                    }
                    result.success(true)
                }

                "stopForegroundService" -> {
                    stopService(Intent(this, ShareForegroundService::class.java))
                    result.success(true)
                }

                "getInitialSharedIntent" -> {
                    result.success(extractSharedIntent(intent))
                }

                else -> result.notImplemented()
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val shared = extractSharedIntent(intent)
        if (shared != null) {
            nativeChannel?.invokeMethod("onSharedIntent", shared)
        }
    }

    private fun extractSharedIntent(src: Intent?): Map<String, Any>? {
        if (src == null) return null
        return when (src.action) {
            Intent.ACTION_SEND -> {
                val text = src.getStringExtra(Intent.EXTRA_TEXT)
                if (!text.isNullOrEmpty()) {
                    mapOf("kind" to "text", "text" to text)
                } else {
                    @Suppress("DEPRECATION")
                    val uri = src.getParcelableExtra<Uri>(Intent.EXTRA_STREAM)
                    uri?.let {
                        val resolved = materializeSharedUri(it)
                        if (resolved != null) mapOf("kind" to "files", "uris" to listOf(resolved)) else null
                    }
                }
            }

            Intent.ACTION_SEND_MULTIPLE -> {
                @Suppress("DEPRECATION")
                val uris = src.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)
                if (!uris.isNullOrEmpty()) {
                    val paths = uris.mapNotNull { materializeSharedUri(it) }
                    if (paths.isNotEmpty()) mapOf("kind" to "files", "uris" to paths) else null
                } else {
                    null
                }
            }

            else -> null
        }
    }

    /**
     * 将 Android Share Sheet 传入的 content:// URI 落地到应用私有缓存目录，
     * 使内嵌 Go 核心（gomobile）可直接按真实文件路径读取做种。
     */
    private fun materializeSharedUri(uri: Uri): String? {
        if (uri.scheme == "file" && !uri.path.isNullOrEmpty()) {
            return uri.path
        }
        return try {
            var displayName = "shared_${System.currentTimeMillis()}"
            contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val idx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (idx >= 0) {
                        val raw = cursor.getString(idx)
                        if (!raw.isNullOrBlank()) {
                            displayName = raw.replace(Regex("[/\\\\:*?\"<>|]"), "_")
                        }
                    }
                }
            }
            val dir = File(cacheDir, "shared_imports")
            if (!dir.exists()) dir.mkdirs()
            val outFile = File(dir, "${System.currentTimeMillis()}_$displayName")
            contentResolver.openInputStream(uri)?.use { input ->
                FileOutputStream(outFile).use { output ->
                    input.copyTo(output)
                }
            } ?: return null
            outFile.absolutePath
        } catch (_: Exception) {
            null
        }
    }
}
