package mybilibili.internal.androidmedia

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.provider.Settings
import dev.mygo.Native
import dev.mygo.NativeCloser
import java.io.File
import java.io.FileInputStream
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger

fun makeAppUpdater(): AppUpdater = AndroidAppUpdater()

internal object UpdateInstallHub {
    private val listeners = CopyOnWriteArrayList<(InstallEvent) -> Unit>()
    private val requestSeq = AtomicInteger(1000)

    fun nextRequestCode(): Int = requestSeq.incrementAndGet()

    fun addListener(cb: (InstallEvent) -> Unit): NativeCloser {
        listeners.add(cb)
        return NativeCloser { listeners.remove(cb) }
    }

    fun emit(status: String, message: String) {
        val ev = InstallEvent(status = status, message = message)
        for (cb in listeners) {
            cb(ev)
        }
    }
}

internal class AndroidAppUpdater : AppUpdater {
    override fun sourceAPKPath(): String {
        return Native.context.applicationInfo?.sourceDir ?: ""
    }

    override fun canRequestPackageInstalls(): Boolean {
        val ctx = Native.context
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            ctx.packageManager.canRequestPackageInstalls()
        } else {
            true
        }
    }

    override fun openInstallPermissionSettings() {
        val ctx = Native.context
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            return
        }
        val intent = Intent(
            Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
            Uri.parse("package:${ctx.packageName}"),
        ).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        ctx.startActivity(intent)
    }

    override fun installAPK(apkPath: String) {
        val ctx = Native.context.applicationContext
        val apkFile = File(apkPath)
        if (!apkFile.isFile || apkFile.length() <= 0L) {
            throw IllegalArgumentException("安装包文件不存在或为空")
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !ctx.packageManager.canRequestPackageInstalls()) {
            UpdateInstallHub.emit("permission_required", "需要开启「允许安装未知应用」权限")
            throw IllegalStateException("未授予安装未知应用权限")
        }

        val installer = ctx.packageManager.packageInstaller
        // 清理历史残留未提交会话，避免系统会话数堆积或卡住包管理队列
        for (info in installer.mySessions) {
            if (!info.isActive) {
                runCatching { installer.abandonSession(info.sessionId) }
            }
        }

        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(ctx.packageName)
            setSize(apkFile.length())
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                runCatching { setRequestUpdateOwnership(true) }
            }
        }

        var sessionId = -1
        var session: PackageInstaller.Session? = null
        try {
            sessionId = installer.createSession(params)
            session = installer.openSession(sessionId)
            FileInputStream(apkFile).use { input ->
                session.openWrite("base.apk", 0L, apkFile.length()).use { output ->
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        val n = input.read(buf)
                        if (n <= 0) break
                        output.write(buf, 0, n)
                    }
                    session.fsync(output)
                }
            }

            // Android 14+ 要求带 FLAG_MUTABLE 的 PendingIntent 必须使用显式组件 Intent
            val callbackIntent = Intent(ctx, UpdateInstallReceiver::class.java).apply {
                action = UpdateInstallReceiver.ACTION_INSTALL_RESULT
            }
            val flags = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE
            } else {
                PendingIntent.FLAG_UPDATE_CURRENT
            }
            val pending = PendingIntent.getBroadcast(
                ctx,
                UpdateInstallHub.nextRequestCode(),
                callbackIntent,
                flags,
            )
            UpdateInstallHub.emit("installing", "正在提交系统安装…")
            session.commit(pending.intentSender)
            session.close()
            session = null
        } catch (t: Throwable) {
            runCatching { session?.abandon() }
            runCatching { session?.close() }
            if (sessionId >= 0) {
                runCatching { installer.abandonSession(sessionId) }
            }
            throw t
        }
    }

    override fun onInstallEvent(cb: (InstallEvent) -> Unit): NativeCloser {
        return UpdateInstallHub.addListener(cb)
    }
}

class UpdateInstallReceiver : BroadcastReceiver() {
    companion object {
        const val ACTION_INSTALL_RESULT = "mybilibili.internal.androidmedia.ACTION_INSTALL_RESULT"
    }

    @Suppress("DEPRECATION")
    override fun onReceive(context: Context, intent: Intent) {
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        val rawMsg = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty()

        when (status) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val confirmIntent = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                    intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
                } else {
                    intent.getParcelableExtra(Intent.EXTRA_INTENT)
                }
                if (confirmIntent == null) {
                    UpdateInstallHub.emit("failed", "系统未返回安装确认界面，请重试")
                    return
                }
                confirmIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                try {
                    context.startActivity(confirmIntent)
                    UpdateInstallHub.emit("pending_user_action", "请在系统弹窗中确认安装更新")
                } catch (e: Throwable) {
                    UpdateInstallHub.emit("failed", "无法拉起系统安装确认页，请返回应用后重试：${e.localizedMessage ?: e.javaClass.simpleName}")
                }
            }

            PackageInstaller.STATUS_SUCCESS -> {
                UpdateInstallHub.emit("success", "新版本已安装完成")
            }

            PackageInstaller.STATUS_FAILURE_ABORTED -> {
                UpdateInstallHub.emit("cancelled", "已取消安装更新")
            }

            PackageInstaller.STATUS_FAILURE_CONFLICT -> {
                UpdateInstallHub.emit("failed", "安装包签名与当前已装版本不一致，无法直接覆盖安装")
            }

            PackageInstaller.STATUS_FAILURE_STORAGE -> {
                UpdateInstallHub.emit("failed", "设备存储空间不足，无法安装更新")
            }

            PackageInstaller.STATUS_FAILURE_INCOMPATIBLE -> {
                UpdateInstallHub.emit("failed", "安装包与当前设备系统或架构不兼容")
            }

            PackageInstaller.STATUS_FAILURE_BLOCKED -> {
                UpdateInstallHub.emit("failed", "安装已被系统策略阻止")
            }

            else -> {
                val detail = if (rawMsg.isNotBlank()) "（$rawMsg）" else ""
                UpdateInstallHub.emit("failed", "系统安装失败$detail")
            }
        }
    }
}
