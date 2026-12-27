package com.multishare.multi_share_gui

import android.content.Intent
import android.net.Uri
import android.os.Build
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

/**
 * Android 主 Activity：注册 MethodChannel 桥接 gomobile 核心、前台服务与系统 Share Sheet。
 */
class MainActivity : FlutterActivity() {
    private val channelName = "com.multishare/native"

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, channelName)
            .setMethodCallHandler { call, result ->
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
                    uri?.let { mapOf("kind" to "files", "uris" to listOf(it.toString())) }
                }
            }

            Intent.ACTION_SEND_MULTIPLE -> {
                @Suppress("DEPRECATION")
                val uris = src.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)
                if (!uris.isNullOrEmpty()) {
                    mapOf("kind" to "files", "uris" to uris.map { it.toString() })
                } else {
                    null
                }
            }

            else -> null
        }
    }
}
