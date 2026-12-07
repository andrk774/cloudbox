package ru.mangoecosystem.cloudbox

import android.app.Activity
import android.content.Intent
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.net.URLConnection

class MainActivity : FlutterActivity() {
    private var pendingExport: Pair<File, MethodChannel.Result>? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "cloudbox/archive-export")
            .setMethodCallHandler { call, result ->
                if (call.method != "save") {
                    result.notImplemented()
                    return@setMethodCallHandler
                }
                if (pendingExport != null) {
                    result.error("busy", "Дождитесь завершения сохранения файла.", null)
                    return@setMethodCallHandler
                }
                try {
                    val source = File(requireNotNull(call.argument<String>("path"))).canonicalFile
                    val root = File(applicationInfo.dataDir, "app_flutter/archive-operations").canonicalFile
                    require(source.toPath().startsWith(root.toPath()) && source.isFile)
                    val relative = root.toPath().relativize(source.toPath())
                    require(relative.nameCount >= 3 && relative.getName(1).toString() == "files")
                    pendingExport = source to result
                    val intent = Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
                        addCategory(Intent.CATEGORY_OPENABLE)
                        type = URLConnection.guessContentTypeFromName(source.name) ?: "application/octet-stream"
                        putExtra(Intent.EXTRA_TITLE, source.name)
                    }
                    startActivityForResult(intent, EXPORT_REQUEST)
                } catch (error: Exception) {
                    pendingExport = null
                    result.error("export", "Не удалось выбрать место сохранения: ${error.message}", null)
                }
            }
    }

    @Deprecated("Activity result bridge for FlutterActivity")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != EXPORT_REQUEST) return
        val request = pendingExport ?: return
        val uri = data?.data
        if (resultCode != Activity.RESULT_OK || uri == null) {
            pendingExport = null
            request.second.success(false)
            return
        }
        // Streaming avoids holding a large archive in the Flutter or JVM heap.
        Thread {
            val failure = runCatching {
                request.first.inputStream().use { input ->
                    val expected = request.first.length()
                    requireNotNull(contentResolver.openOutputStream(uri, "wt")).use { output ->
                        check(input.copyTo(output, 64 * 1024) == expected) { "Размер файла изменился" }
                        output.flush()
                    }
                }
            }.exceptionOrNull()
            runOnUiThread {
                pendingExport = null
                if (failure == null) request.second.success(true)
                else request.second.error("export", "Файл сохранён не полностью. Повторите сохранение: ${failure.message}", null)
            }
        }.start()
    }

    private companion object { const val EXPORT_REQUEST = 8164 }
}
