package fr.clipdl.app

import android.app.Application
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.Uri
import android.os.IBinder
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job as CoJob
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

class ClipApp : Application() {
    override fun onCreate() {
        super.onCreate()
        Engine.init(this)
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(DownloadService.CH_PROGRESS, "Téléchargements en cours", NotificationManager.IMPORTANCE_LOW))
        nm.createNotificationChannel(NotificationChannel(DownloadService.CH_DONE, "Téléchargements terminés", NotificationManager.IMPORTANCE_DEFAULT))
    }
}

/** Service au premier plan : telecharge les liens les uns apres les autres, meme appli fermee. */
class DownloadService : Service() {
    companion object {
        const val CH_PROGRESS = "progress"
        const val CH_DONE = "done"
        private const val NOTIF_ID = 1

        fun enqueue(ctx: Context, url: String, fmt: Fmt): Boolean {
            val id = Jobs.add(url, fmt) ?: return false
            start(ctx, "run", id)
            return true
        }

        fun retry(ctx: Context, id: Int) {
            Jobs.update(id) { it.copy(status = "pending", err = "", pct = -1f, phase = "") }
            start(ctx, "run", id)
        }

        fun cancel(ctx: Context, id: Int) = start(ctx, "cancel", id)

        private fun start(ctx: Context, action: String, id: Int) {
            val i = Intent(ctx, DownloadService::class.java).setAction(action).putExtra("id", id)
            ContextCompat.startForegroundService(ctx, i)
        }
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val queue = Channel<Int>(Channel.UNLIMITED)
    private val running = mutableMapOf<Int, CoJob>()

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        ServiceCompat.startForeground(this, NOTIF_ID, progressNotif("KasumiDL", "Préparation…", -1f), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        scope.launch { worker() }
        scope.launch {
            Jobs.list.collect { list -> // notification de progression
                val cur = list.firstOrNull { it.status == "running" } ?: return@collect
                val text = when (cur.phase) {
                    "gif" -> "Conversion en GIF…"
                    "save" -> "Enregistrement…"
                    else -> if (cur.pct >= 0) "${cur.pct.toInt()} %" else "Analyse…"
                }
                val waiting = list.count { it.status == "pending" }
                val title = cur.title.ifEmpty { cur.site } + if (waiting > 0) " (+$waiting)" else ""
                notify(NOTIF_ID, progressNotif(title, text, cur.pct))
            }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val id = intent?.getIntExtra("id", -1) ?: -1
        when (intent?.action) {
            "run" -> if (id > 0) queue.trySend(id)
            "cancel" -> if (id > 0) {
                Jobs.update(id) { if (it.active) it.copy(status = "canceled", phase = "") else it }
                Engine.cancel(id)
                running[id]?.cancel()
            }
        }
        if (!Jobs.anyActive()) stopIfIdle()
        return START_NOT_STICKY
    }

    private suspend fun worker() {
        Engine.ready.first { it }
        for (id in queue) {
            val j = Jobs.get(id) ?: continue
            if (j.status != "pending") { stopIfIdle(); continue }
            val job = scope.launch(Dispatchers.IO) { Engine.process(id) }
            running[id] = job
            job.join()
            running.remove(id)
            Jobs.get(id)?.let { doneNotif(it) }
            Updater.check(this) // au plus toutes les 6 h
            stopIfIdle()
        }
    }

    private fun stopIfIdle() {
        if (!Jobs.anyActive()) {
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf()
        }
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    private fun openApp(): PendingIntent = PendingIntent.getActivity(
        this, 0, Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun progressNotif(title: String, text: String, pct: Float) =
        NotificationCompat.Builder(this, CH_PROGRESS)
            .setSmallIcon(R.drawable.ic_stat)
            .setContentTitle(title)
            .setContentText(text)
            .setOnlyAlertOnce(true)
            .setOngoing(true)
            .setContentIntent(openApp())
            .setProgress(100, if (pct >= 0) pct.toInt() else 0, pct < 0)
            .build()

    private fun doneNotif(j: fr.clipdl.app.Job) {
        val b = NotificationCompat.Builder(this, CH_DONE).setSmallIcon(R.drawable.ic_stat).setAutoCancel(true)
        when (j.status) {
            "done" -> {
                val f = j.files.lastOrNull()
                val open = if (f != null) PendingIntent.getActivity(
                    this, j.id,
                    Intent(Intent.ACTION_VIEW).setDataAndType(Uri.parse(f.uri), f.mime)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK),
                    PendingIntent.FLAG_IMMUTABLE,
                ) else openApp()
                b.setContentTitle(if (j.files.size > 1) "${j.files.size} fichiers téléchargés ✓" else "Téléchargé ✓")
                    .setContentText(j.title.ifEmpty { j.site } + " · " + (f?.folder ?: ""))
                    .setContentIntent(open)
            }
            "error" -> b.setContentTitle("Échec du téléchargement").setContentText(j.err.lines().first())
                .setStyle(NotificationCompat.BigTextStyle().bigText(j.err)).setContentIntent(openApp())
            else -> return
        }
        notify(1000 + j.id, b.build())
    }

    private fun notify(id: Int, n: android.app.Notification) {
        try { NotificationManagerCompat.from(this).notify(id, n) } catch (_: SecurityException) {}
    }
}
