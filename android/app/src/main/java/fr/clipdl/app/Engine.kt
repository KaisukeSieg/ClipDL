package fr.clipdl.app

import android.content.ContentValues
import android.content.Context
import android.os.Environment
import android.provider.MediaStore
import android.text.Html
import android.webkit.CookieManager
import android.webkit.MimeTypeMap
import com.yausername.ffmpeg.FFmpeg
import com.yausername.youtubedl_android.YoutubeDL
import com.yausername.youtubedl_android.YoutubeDLRequest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.zip.ZipInputStream

object Engine {
    lateinit var app: Context
    val ready = MutableStateFlow(false)
    val status = MutableStateFlow("Préparation…")
    private var qjs: String? = null
    private val xGifs = java.util.Collections.synchronizedSet(mutableSetOf<String>()) // fichiers = GIF de X

    fun init(ctx: Context) {
        app = ctx.applicationContext
        Thread {
            try {
                status.value = "Préparation de yt-dlp…"
                YoutubeDL.getInstance().init(app)
                FFmpeg.getInstance().init(app)
                val q = File(app.applicationInfo.nativeLibraryDir, "libqjs.so")
                if (q.exists()) qjs = q.absolutePath
                val prefs = Prefs(app)
                if (System.currentTimeMillis() - prefs.lastUpdate > 24L * 3600 * 1000) {
                    status.value = "Mise à jour de yt-dlp…"
                    if (updateYtdlp()) prefs.lastUpdate = System.currentTimeMillis()
                }
                status.value = if (qjs != null) "Prêt · YouTube ✓" else "Prêt"
                ready.value = true
            } catch (e: Throwable) {
                status.value = "Erreur au démarrage : ${e.message}"
            }
        }.start()
    }

    /** Met yt-dlp a jour (canal stable) - par reflexion pour supporter les versions de la bibliotheque. */
    private fun updateYtdlp(): Boolean = try {
        val ydl = YoutubeDL.getInstance()
        val m = ydl.javaClass.methods.first { it.name == "updateYoutubeDL" && it.parameterTypes.size == 2 }
        val stable = m.parameterTypes[1].enumConstants?.firstOrNull { it.toString().contains("STABLE", true) }
        m.invoke(ydl, app, stable)
        true
    } catch (e: Throwable) {
        false
    }

    fun cancel(id: Int) {
        try { YoutubeDL.getInstance().destroyProcessById(id.toString()) } catch (_: Throwable) {}
    }

    // ------------------------------------------------------------------ traitement d'un lien

    suspend fun process(id: Int) {
        val job = Jobs.get(id) ?: return
        val work = File(app.cacheDir, "job$id").apply { deleteRecursively(); mkdirs() }
        val set: ((Job) -> Job) -> Unit = { f -> Jobs.update(id, f) }
        try {
            set { it.copy(status = "running", pct = -1f, err = "", phase = "") }
            val cookies = withContext(Dispatchers.Main) { cookiesFor(job.url) }
            var files = withContext(Dispatchers.IO) { fetch(job, work, cookies, set) }
            files = withContext(Dispatchers.IO) { postProcess(job, files, set) }
            if (files.isEmpty()) throw ClipException("Rien n'a été téléchargé.")
            set { it.copy(phase = "save") }
            val site = Jobs.get(id)?.site ?: job.site
            val saved = withContext(Dispatchers.IO) { files.map { save(it, site) } }
            if (Jobs.get(id)?.status == "canceled") return
            set { it.copy(status = "done", pct = 100f, phase = "", files = saved) }
        } catch (e: Throwable) {
            if (Jobs.get(id)?.status == "canceled") return
            set { it.copy(status = "error", phase = "", err = humanize(e.message ?: e.toString())) }
        } finally {
            work.deleteRecursively()
        }
    }

    private fun fetch(job: Job, work: File, cookies: String?, set: ((Job) -> Job) -> Unit): List<File> {
        val u = job.url
        Sites.pixivId(u)?.let { return Pixiv.run(it, job, work, cookies, set) }
        Sites.giphyId(u)?.let { gid ->
            set { it.copy(site = "Giphy", title = "giphy-$gid", thumb = "https://i.giphy.com/$gid.gif") }
            return listOf(Net.download("https://i.giphy.com/$gid.gif", work, "giphy-$gid") { p -> set { it.copy(pct = p) } })
        }
        Sites.mediaExt(u)?.let {
            val base = Net.safeName(u.substringBefore('?').substringAfterLast('/').substringBeforeLast('.'))
            set { it.copy(title = base) }
            val hdr = if (Sites.match(Sites.host(u), "pximg.net")) Pixiv.headers(null) else mapOf("Referer" to u)
            return listOf(Net.download(u, work, base, hdr) { p -> set { it.copy(pct = p) } })
        }
        Sites.tweetId(u)?.let { tid ->
            // X : fxtwitter dit exactement ce que contient le post (GIF, photos, videos)
            val fx = try { fxTwitter(tid, job, work, set) } catch (e: Exception) { null }
            if (fx != null) return fx
        }
        return try {
            ytdlp(job, work, cookies, set)
        } catch (e: ClipException) {
            if (e.message?.contains("Unsupported URL", true) == true) page(job, work, set) else throw e
        }
    }

    // ------------------------------------------------------------------ yt-dlp

    private fun ytdlp(job: Job, work: File, cookies: String?, set: ((Job) -> Job) -> Unit): List<File> {
        val req = YoutubeDLRequest(job.url)
        req.addOption("-P", work.absolutePath)
        req.addOption("-o", "%(uploader,uploader_id,channel|Inconnu).40B - %(title,id).70B [%(id)s].%(ext)s")
        req.addOption("--no-mtime")
        req.addOption("--trim-filenames", "140")
        req.addOption("--retries", "5")
        req.addOption("--fragment-retries", "5")
        req.addOption("-N", "4")
        req.addOption("--playlist-end", "30")
        req.addOption("-S", "res,fps,vcodec:h264,acodec:aac")
        req.addOption("--write-info-json") // titre, auteur et miniature pendant le telechargement
        when (job.format) {
            Fmt.MP3 -> { req.addOption("-f", "ba/b"); req.addOption("-x"); req.addOption("--audio-format", "mp3"); req.addOption("--audio-quality", "0") }
            Fmt.MKV -> { req.addOption("-f", "bv*+ba/b"); req.addOption("--merge-output-format", "mkv"); req.addOption("--remux-video", "mkv") }
            Fmt.MP4, Fmt.GIF -> { req.addOption("-f", "bv*+ba/b"); req.addOption("--merge-output-format", "mp4"); req.addOption("--remux-video", "mp4") }
            Fmt.AUTO -> { req.addOption("-f", "bv*+ba/b"); req.addOption("--merge-output-format", "mp4") }
        }
        qjs?.let { req.addOption("--js-runtimes", "quickjs:$it") }
        if (cookies != null) {
            val cf = File(work, "cookies.txt").apply { writeText(cookies) }
            req.addOption("--cookies", cf.absolutePath)
        }
        var gotInfo = false
        try {
            YoutubeDL.getInstance().execute(req, job.id.toString()) { progress, _, _ ->
                if (!gotInfo) gotInfo = readInfo(work, set)
                set { it.copy(pct = progress) }
            }
        } catch (e: Throwable) {
            val msg = e.message ?: e.toString()
            val err = msg.lines().lastOrNull { it.startsWith("ERROR:") } ?: msg.lines().lastOrNull { it.isNotBlank() } ?: msg
            throw ClipException(err)
        }
        if (!gotInfo) readInfo(work, set)
        return work.walkTopDown().filter {
            it.isFile && it.name != "cookies.txt" &&
                !it.name.endsWith(".part") && !it.name.endsWith(".ytdl") && !it.name.endsWith(".json")
        }.toList()
    }

    /** Lit le .info.json ecrit par yt-dlp avant le telechargement. */
    private fun readInfo(work: File, set: ((Job) -> Job) -> Unit): Boolean {
        val f = work.listFiles()?.firstOrNull { it.name.endsWith(".info.json") } ?: return false
        return try {
            val js = JSONObject(f.readText())
            val title = js.optString("title").takeIf { it.isNotEmpty() && it != "null" }
            val who = listOf("uploader", "uploader_id", "channel").map { js.optString(it) }.firstOrNull { it.isNotEmpty() && it != "null" } ?: ""
            val thumb = js.optString("thumbnail").takeIf { it.startsWith("http") } ?: ""
            set { it.copy(title = title ?: it.title, uploader = who, thumb = thumb) }
            true
        } catch (e: Exception) {
            false // fichier en cours d'ecriture : on reessaiera
        }
    }

    // ------------------------------------------------------------------ X via fxtwitter

    private fun fxTwitter(tid: String, job: Job, work: File, set: ((Job) -> Job) -> Unit): List<File>? {
        val js = JSONObject(Net.text("https://api.fxtwitter.com/status/$tid"))
        val tw = js.optJSONObject("tweet") ?: return null
        val all = tw.optJSONObject("media")?.optJSONArray("all") ?: return null
        if (all.length() == 0) return null
        val media = (0 until all.length()).map { all.getJSONObject(it) }
        // une vraie video (avec son) : yt-dlp fait mieux (fusion, formats)
        if (media.any { it.optString("type") == "video" } && job.format != Fmt.GIF) return null
        val author = tw.optJSONObject("author")?.optString("screen_name") ?: ""
        val title = tw.optString("text").replace(Regex("\\s+"), " ").take(120).ifEmpty { tid }
        set { it.copy(title = title, uploader = author, thumb = media[0].optString("thumbnail_url").ifEmpty { media[0].optString("url") }) }
        val stem = Net.safeName("$author - $title", 80) + " [$tid]"
        val out = mutableListOf<File>()
        media.forEachIndexed { i, m ->
            var url = m.optString("url")
            if (url.isEmpty()) return@forEachIndexed
            if (m.optString("type") == "photo" && url.contains("pbs.twimg.com") && !url.contains("?")) url += "?name=orig"
            val name = if (media.size > 1) "${stem}_${i + 1}" else stem
            val f = Net.download(url, work, name) { p -> set { it.copy(pct = (i * 100f + p) / media.size) } }
            if (m.optString("type") == "gif") xGifs += f.absolutePath // c'est un "GIF" de X
            out += f
        }
        return out
    }

    // ------------------------------------------------------------------ page quelconque (site inconnu de yt-dlp)

    private val metaRe = Regex("""<meta\b[^>]*>""", RegexOption.IGNORE_CASE)
    private val attrRe = Regex("""\b(property|name|content)\s*=\s*(?:"([^"]*)"|'([^']*)')""", RegexOption.IGNORE_CASE)
    private val gifRe = Regex("""https?:(?:\\?/){2}[^"'\s<>()]+?\.gif(?:\?[^"'\s<>()]*)?""")

    private fun page(job: Job, work: File, set: ((Job) -> Job) -> Unit): List<File> {
        val doc = Net.text(job.url, mapOf("Accept" to "text/html,*/*"), 6 shl 20)
        val metas = mutableMapOf<String, MutableList<String>>()
        metaRe.findAll(doc).forEach { tag ->
            var key = ""; var content = ""
            attrRe.findAll(tag.value).forEach { a ->
                val v = a.groupValues[2] + a.groupValues[3]
                if (a.groupValues[1].equals("content", true)) content = v else if (key.isEmpty()) key = v.lowercase()
            }
            if (key.isNotEmpty() && content.isNotEmpty())
                metas.getOrPut(key) { mutableListOf() } += Html.fromHtml(content, Html.FROM_HTML_MODE_LEGACY).toString()
        }
        fun get(vararg k: String) = k.flatMap { metas[it] ?: emptyList() }.filter { it.startsWith("http") }
        val images = get("og:image:secure_url", "og:image:url", "og:image", "twitter:image", "twitter:image:src")
        val videos = get("og:video:secure_url", "og:video:url", "og:video", "twitter:player:stream")
        val pick = images.firstOrNull { Sites.mediaExt(it) == "gif" }
            ?: videos.firstOrNull { Sites.mediaExt(it) in setOf("mp4", "webm", "mov") }
            ?: gifRe.find(doc)?.value?.replace("\\/", "/")
            ?: images.firstOrNull()
            ?: throw ClipException("Aucune vidéo ni GIF trouvé sur cette page.")
        val title = metas["og:title"]?.firstOrNull() ?: job.site
        set { it.copy(title = title, thumb = images.firstOrNull() ?: "") }
        return listOf(Net.download(pick, work, Net.safeName(title), mapOf("Referer" to job.url)) { p -> set { it.copy(pct = p) } })
    }

    // ------------------------------------------------------------------ apres telechargement : GIF

    private val videoExts = setOf("mp4", "webm", "mov", "m4v", "mkv")

    private fun postProcess(job: Job, files: List<File>, set: ((Job) -> Job) -> Unit): List<File> {
        val label = Jobs.get(job.id)?.site ?: job.site
        val autoGif = job.format == Fmt.AUTO && Prefs(app).autoGif && Sites.gifSite(label)
        return files.map { f ->
            val isVideo = f.extension.lowercase() in videoExts
            val xGif = xGifs.remove(f.absolutePath)
            val toGif = isVideo && (job.format == Fmt.GIF || (autoGif && (xGif || isSilentShort(f))))
            if (!toGif) return@map f
            set { it.copy(phase = "gif", pct = 0f) }
            val out = File(f.parentFile, f.nameWithoutExtension + ".gif")
            try {
                GifMaker.fromVideo(f, out) { p -> set { it.copy(pct = p) } }
                f.delete()
                out
            } catch (e: Throwable) {
                out.delete()
                f
            }
        }
    }

    private fun isSilentShort(f: File): Boolean {
        val mmr = android.media.MediaMetadataRetriever()
        return try {
            mmr.setDataSource(f.absolutePath)
            val audio = mmr.extractMetadata(android.media.MediaMetadataRetriever.METADATA_KEY_HAS_AUDIO) == "yes"
            val dur = mmr.extractMetadata(android.media.MediaMetadataRetriever.METADATA_KEY_DURATION)?.toLongOrNull() ?: 0L
            !audio && dur in 1..60_000
        } catch (e: Exception) {
            false
        } finally {
            mmr.release()
        }
    }

    // ------------------------------------------------------------------ rangement dans la galerie

    private val imageExts = setOf("gif", "png", "jpg", "jpeg", "webp", "avif", "bmp")
    private val audioExts = setOf("mp3", "m4a", "opus", "ogg", "flac", "wav", "aac")

    private fun save(f: File, site: String): Saved {
        val ext = f.extension.lowercase()
        val sub = ext.uppercase().let { if (it == "JPEG") "JPG" else it }
        val vol = MediaStore.VOLUME_EXTERNAL_PRIMARY
        val (collection, root) = when (ext) {
            in imageExts -> MediaStore.Images.Media.getContentUri(vol) to Environment.DIRECTORY_PICTURES
            in videoExts -> MediaStore.Video.Media.getContentUri(vol) to Environment.DIRECTORY_MOVIES
            in audioExts -> MediaStore.Audio.Media.getContentUri(vol) to Environment.DIRECTORY_MUSIC
            else -> MediaStore.Downloads.getContentUri(vol) to Environment.DIRECTORY_DOWNLOADS
        }
        val folder = buildString {
            append(root).append("/ClipDL/").append(sub)
            if (Prefs(app).sortSite && site.isNotEmpty()) append("/").append(Net.safeName(site, 40))
        }
        val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: when (ext) {
            "mkv" -> "video/x-matroska"; "webp" -> "image/webp"; "avif" -> "image/avif"; else -> "application/octet-stream"
        }
        val values = ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, f.name)
            put(MediaStore.MediaColumns.MIME_TYPE, mime)
            put(MediaStore.MediaColumns.RELATIVE_PATH, folder)
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }
        val cr = app.contentResolver
        val uri = cr.insert(collection, values) ?: throw ClipException("Impossible d'enregistrer dans la galerie.")
        cr.openOutputStream(uri)?.use { o -> f.inputStream().use { it.copyTo(o) } }
            ?: throw ClipException("Impossible d'écrire le fichier.")
        values.clear()
        values.put(MediaStore.MediaColumns.IS_PENDING, 0)
        cr.update(uri, values, null, null)
        return Saved(uri.toString(), f.name, mime, folder)
    }

    // ------------------------------------------------------------------ cookies (comptes connectes dans l'appli)

    /** Fichier cookies Netscape pour le site du lien, depuis les connexions faites dans l'appli. */
    fun cookiesFor(url: String): String? {
        val host = Sites.host(url).ifEmpty { return null }
        val base = host.split('.').takeLast(2).joinToString(".")
        val cm = try { CookieManager.getInstance() } catch (e: Throwable) { return null }
        val raw = cm.getCookie("https://$host") ?: cm.getCookie("https://www.$base") ?: return null
        val exp = System.currentTimeMillis() / 1000 + 30L * 24 * 3600
        val sb = StringBuilder("# Netscape HTTP Cookie File\n")
        raw.split(";").map { it.trim() }.filter { it.contains('=') }.forEach { kv ->
            val name = kv.substringBefore('='); val value = kv.substringAfter('=')
            sb.append(".$base\tTRUE\t/\tTRUE\t$exp\t$name\t$value\n")
        }
        return sb.toString()
    }

    fun pixivSession(): String? = try {
        CookieManager.getInstance().getCookie("https://www.pixiv.net")
            ?.split(";")?.map { it.trim() }?.firstOrNull { it.startsWith("PHPSESSID=") }
            ?.substringAfter('=')?.takeIf { it.contains('_') }
    } catch (e: Throwable) {
        null
    }

    fun connected(site: String): Boolean = try {
        val cm = CookieManager.getInstance()
        when (site) {
            "Pixiv" -> pixivSession() != null
            "Instagram" -> cm.getCookie("https://www.instagram.com")?.contains("sessionid=") == true
            "X" -> cm.getCookie("https://x.com")?.contains("auth_token=") == true
            else -> false
        }
    } catch (e: Throwable) {
        false
    }

    // ------------------------------------------------------------------ messages d'erreur lisibles

    fun humanize(raw: String): String {
        var m = raw.replace(Regex("\u001B\\[[0-9;]*m"), "").removePrefix("ERROR:").trim()
        m = m.replace(Regex("""^\[[^\]]+\]\s*[^:\s]*:\s*"""), "")
        m.indexOf(" Use --").let { if (it > 0) m = m.substring(0, it) }
        val low = m.lowercase()
        return when {
            "unsupported url" in low -> "Aucune vidéo ni GIF trouvé sur cette page."
            "no video" in low -> "Ce post ne contient pas de vidéo."
            "confirm you" in low && "bot" in low -> "YouTube demande de prouver que tu n'es pas un robot. Réessaie plus tard."
            "requested format is not available" in low || "javascript runtime" in low ->
                "YouTube n'a donné aucun format téléchargeable (module YouTube indisponible sur ce téléphone)."
            listOf("login", "log in", "sign in", "cookies", "private", "rate-limit", "rate limit", "not available").any { it in low } ->
                "Le site demande d'être connecté.\nAstuce : dans KasumiDL → Comptes, connecte-toi au site, puis Réessayer."
            else -> m
        }
    }
}

/** Pixiv : illustrations, mangas et ugoira (animations -> GIF). */
object Pixiv {
    fun headers(sess: String?): Map<String, String> {
        val h = mutableMapOf("Referer" to "https://www.pixiv.net/", "Accept-Language" to "fr,en;q=0.8")
        if (sess != null) h["Cookie"] = "PHPSESSID=$sess"
        return h
    }

    private val loginMsg = "Cette œuvre Pixiv demande d'être connecté (R-18 ou réservée aux abonnés).\nDans KasumiDL → Comptes → Pixiv, connecte-toi puis Réessayer."

    private fun api(path: String, sess: String?): Any {
        val js = JSONObject(Net.text("https://www.pixiv.net/ajax/$path", headers(sess)))
        if (js.optBoolean("error")) throw ClipException(js.optString("message").ifEmpty { loginMsg })
        return js.get("body")
    }

    fun run(id: String, job: Job, work: File, cookies: String?, set: ((Job) -> Job) -> Unit): List<File> {
        val sess = Engine.pixivSession()
        val info = api("illust/$id", sess) as JSONObject
        val title = info.optString("illustTitle").ifEmpty { id }
        val user = info.optString("userName")
        val urls = info.optJSONObject("urls")
        set { it.copy(site = "Pixiv", title = title, uploader = user, thumb = urls?.optString("small")?.takeIf { s -> s != "null" } ?: "") }
        val stem = Net.safeName("$user - $title", 90) + " [$id]"
        val hdr = headers(null)

        if (info.optInt("illustType") == 2) { // ugoira
            val meta = api("illust/$id/ugoira_meta", sess) as JSONObject
            val src = meta.optString("originalSrc").ifEmpty { meta.optString("src") }
            val frames = meta.optJSONArray("frames") ?: throw ClipException(loginMsg)
            if (src.isEmpty() || src == "null") throw ClipException(loginMsg)
            val zip = Net.download(src, work, "frames", hdr) { p -> set { it.copy(pct = p * 0.5f) } }
            val dir = File(work, "frames").apply { mkdirs() }
            ZipInputStream(zip.inputStream()).use { zin ->
                while (true) {
                    val e = zin.nextEntry ?: break
                    val name = File(e.name).name
                    if (!e.isDirectory && name.isNotEmpty()) File(dir, name).outputStream().use { zin.copyTo(it) }
                }
            }
            val files = mutableListOf<File>(); val delays = mutableListOf<Int>()
            for (i in 0 until frames.length()) {
                val fr = frames.getJSONObject(i)
                val f = File(dir, File(fr.optString("file")).name)
                if (f.exists()) { files += f; delays += fr.optInt("delay", 100) }
            }
            set { it.copy(phase = "gif", pct = 50f) }
            val out = File(work, "$stem.gif")
            GifMaker.fromFrames(files, delays, out) { p -> set { it.copy(pct = 50f + p / 2) } }
            return listOf(out)
        }

        var originals = listOfNotNull(urls?.optString("original")?.takeIf { it.isNotEmpty() && it != "null" })
        if (info.optInt("pageCount", 1) > 1) {
            try {
                val pages = api("illust/$id/pages", sess) as JSONArray
                originals = (0 until pages.length()).mapNotNull {
                    pages.getJSONObject(it).optJSONObject("urls")?.optString("original")?.takeIf { s -> s.isNotEmpty() && s != "null" }
                }
            } catch (_: Exception) {}
        }
        if (originals.isEmpty()) throw ClipException(loginMsg)
        return originals.mapIndexed { i, u ->
            val name = if (originals.size > 1) "${stem}_p$i" else stem
            Net.download(u, work, name, hdr) { p -> set { it.copy(pct = (i * 100f + p) / originals.size) } }
        }
    }
}
