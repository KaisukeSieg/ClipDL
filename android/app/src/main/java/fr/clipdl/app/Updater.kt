package fr.clipdl.app

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withContext
import org.json.JSONArray
import java.io.File

/** Mises a jour : l'appli regarde les Releases GitHub (android-vX.Y.Z) et s'installe en un geste. */
object Updater {
    private const val API = "https://api.github.com/repos/KaisukeSieg/KasumiDL/releases?per_page=30"
    private const val API_OLD = "https://api.github.com/repos/KaisukeSieg/ClipDL/releases?per_page=30" // ancien nom du dépôt

    data class Rel(val version: String, val apkUrl: String, val notes: String)

    val available = MutableStateFlow<Rel?>(null)
    val state = MutableStateFlow("") // "" | download | install | perm | error:message
    val pct = MutableStateFlow(0f)

    fun installedVersion(ctx: Context): String = try {
        ctx.packageManager.getPackageInfo(ctx.packageName, 0).versionName ?: "0"
    } catch (e: Exception) {
        "0"
    }

    fun newer(a: String, b: String): Boolean {
        val pa = a.split('.'); val pb = b.split('.')
        for (i in 0 until maxOf(pa.size, pb.size)) {
            val x = pa.getOrNull(i)?.toIntOrNull() ?: 0
            val y = pb.getOrNull(i)?.toIntOrNull() ?: 0
            if (x != y) return x > y
        }
        return false
    }

    /** Verifie (au plus toutes les 6 h sauf si [force]). Renvoie true si une mise a jour existe. */
    suspend fun check(ctx: Context, force: Boolean = false): Boolean = withContext(Dispatchers.IO) {
        val p = ctx.getSharedPreferences("clipdl", Context.MODE_PRIVATE)
        val now = System.currentTimeMillis()
        if (!force && now - p.getLong("lastUpdCheck", 0L) < 6L * 3600 * 1000) return@withContext available.value != null
        try {
            val hdr = mapOf("Accept" to "application/vnd.github+json")
            val arr = JSONArray(try { Net.text(API, hdr) } catch (e: Exception) { Net.text(API_OLD, hdr) })
            p.edit().putLong("lastUpdCheck", now).apply()
            var best: Rel? = null
            for (i in 0 until arr.length()) {
                val r = arr.getJSONObject(i)
                val tag = r.optString("tag_name")
                if (r.optBoolean("draft") || r.optBoolean("prerelease") || !tag.startsWith("android-v")) continue
                val v = tag.removePrefix("android-v")
                if (best != null && !newer(v, best.version)) continue
                val assets = r.optJSONArray("assets") ?: continue
                for (k in 0 until assets.length()) {
                    val a = assets.getJSONObject(k)
                    if (a.optString("name").endsWith(".apk")) best = Rel(v, a.optString("browser_download_url"), r.optString("body"))
                }
            }
            val b = best
            if (b != null && newer(b.version, installedVersion(ctx))) {
                val wasKnown = available.value?.version == b.version
                available.value = b
                if (!wasKnown && p.getString("notifiedUpd", "") != b.version) {
                    p.edit().putString("notifiedUpd", b.version).apply()
                    notifyAvailable(ctx, b)
                }
                true
            } else {
                available.value = null
                false
            }
        } catch (e: Exception) {
            available.value != null
        }
    }

    private fun notifyAvailable(ctx: Context, r: Rel) {
        val open = PendingIntent.getActivity(
            ctx, 77, Intent(ctx, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK), PendingIntent.FLAG_IMMUTABLE,
        )
        val n = NotificationCompat.Builder(ctx, DownloadService.CH_DONE).setSmallIcon(R.drawable.ic_stat)
            .setContentTitle("Mise à jour KasumiDL ${r.version} ✨").setContentText("Touche pour l'installer en un geste")
            .setContentIntent(open).setAutoCancel(true).build()
        try { NotificationManagerCompat.from(ctx).notify(4242, n) } catch (_: SecurityException) {}
    }

    /** Telecharge l'APK puis lance l'installation (Android demande de confirmer). */
    suspend fun install(ctx: Context) {
        val r = available.value ?: return
        if (state.value == "download" || state.value == "install") return
        if (!ctx.packageManager.canRequestPackageInstalls()) {
            state.value = "perm"
            ctx.startActivity(
                Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${ctx.packageName}"))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            )
            return
        }
        try {
            state.value = "download"; pct.value = 0f
            val apk = withContext(Dispatchers.IO) {
                val dir = File(ctx.cacheDir, "update").apply { deleteRecursively(); mkdirs() }
                Net.download(r.apkUrl, dir, "ClipDL-${r.version}", emptyMap(), "apk") { p -> pct.value = p }
            }
            state.value = "install"
            withContext(Dispatchers.IO) {
                val pi = ctx.packageManager.packageInstaller
                val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
                params.setAppPackageName(ctx.packageName)
                val sid = pi.createSession(params)
                pi.openSession(sid).use { s ->
                    s.openWrite("clipdl.apk", 0, apk.length()).use { out ->
                        apk.inputStream().use { it.copyTo(out) }
                        s.fsync(out)
                    }
                    val flags = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
                    val cb = PendingIntent.getBroadcast(ctx, sid, Intent(ctx, InstallReceiver::class.java).setPackage(ctx.packageName), flags or PendingIntent.FLAG_UPDATE_CURRENT)
                    s.commit(cb.intentSender)
                }
            }
        } catch (e: Exception) {
            state.value = "error:" + (e.message ?: e.toString())
        }
    }
}

/** Retour de l'installateur Android : affiche la confirmation, ou l'erreur. */
class InstallReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        when (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, -999)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val confirm: Intent? = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
                else @Suppress("DEPRECATION") intent.getParcelableExtra(Intent.EXTRA_INTENT)
                confirm?.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)?.let { context.startActivity(it) }
            }
            PackageInstaller.STATUS_SUCCESS -> Updater.state.value = ""
            else -> Updater.state.value = "error:" + (intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE) ?: "installation annulée")
        }
    }
}
