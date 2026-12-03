package fr.clipdl.app

import android.content.Context
import android.net.Uri
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow

enum class Fmt(val id: String, val label: String) {
    AUTO("auto", "Auto"), MP4("mp4", "MP4"), MKV("mkv", "MKV"), GIF("gif", "GIF"), MP3("mp3", "MP3");

    companion object {
        fun of(s: String?): Fmt = entries.firstOrNull { it.id == s } ?: AUTO
    }
}

data class Saved(val uri: String, val name: String, val mime: String, val folder: String)

data class Job(
    val id: Int,
    val url: String,
    val format: Fmt,
    val site: String,
    val status: String = "pending", // pending | running | done | error | canceled
    val title: String = "",
    val uploader: String = "",
    val thumb: String = "",
    val pct: Float = -1f,
    val phase: String = "",
    val files: List<Saved> = emptyList(),
    val err: String = "",
) {
    val active get() = status == "pending" || status == "running"
}

/** Liste des telechargements, partagee entre l'interface et le service. */
object Jobs {
    private val _list = MutableStateFlow<List<Job>>(emptyList())
    val list: StateFlow<List<Job>> = _list
    private var next = 0

    @Synchronized
    fun add(url: String, fmt: Fmt): Int? {
        if (_list.value.any { it.url == url && it.format == fmt && (it.active || it.status == "done") }) return null
        val j = Job(++next, url, fmt, Sites.label(url))
        _list.value = _list.value + j
        return j.id
    }

    fun get(id: Int): Job? = _list.value.firstOrNull { it.id == id }

    @Synchronized
    fun update(id: Int, f: (Job) -> Job) {
        _list.value = _list.value.map { if (it.id == id) f(it) else it }
    }

    @Synchronized
    fun remove(id: Int) {
        _list.value = _list.value.filterNot { it.id == id && !it.active }
    }

    @Synchronized
    fun clearFinished() {
        _list.value = _list.value.filter { it.active || it.status == "error" }
    }

    fun anyActive() = _list.value.any { it.active }
}

/** Reglages simples. */
class Prefs(ctx: Context) {
    private val p = ctx.getSharedPreferences("clipdl", Context.MODE_PRIVATE)
    var askFormat: Boolean
        get() = p.getBoolean("askFormat", false)
        set(v) = p.edit().putBoolean("askFormat", v).apply()
    var sortSite: Boolean
        get() = p.getBoolean("sortSite", true)
        set(v) = p.edit().putBoolean("sortSite", v).apply()
    var autoGif: Boolean
        get() = p.getBoolean("autoGif", true)
        set(v) = p.edit().putBoolean("autoGif", v).apply()
    var theme: String
        get() = p.getString("theme", "sieste") ?: "sieste"
        set(v) = p.edit().putString("theme", v).apply()
    var lastUpdate: Long
        get() = p.getLong("lastUpdate", 0L)
        set(v) = p.edit().putLong("lastUpdate", v).apply()
}

object Sites {
    private val names = listOf(
        "x.com" to "X", "twitter.com" to "X", "fxtwitter.com" to "X", "vxtwitter.com" to "X", "fixupx.com" to "X",
        "instagram.com" to "Instagram", "tiktok.com" to "TikTok", "youtube.com" to "YouTube", "youtu.be" to "YouTube",
        "pixiv.net" to "Pixiv", "pximg.net" to "Pixiv", "giphy.com" to "Giphy", "tenor.com" to "Tenor",
        "reddit.com" to "Reddit", "redd.it" to "Reddit", "imgur.com" to "Imgur", "tumblr.com" to "Tumblr",
        "bsky.app" to "Bluesky", "twitch.tv" to "Twitch", "facebook.com" to "Facebook", "vimeo.com" to "Vimeo",
        "discordapp.com" to "Discord", "discordapp.net" to "Discord", "discord.com" to "Discord",
    )

    fun host(url: String): String = try {
        (Uri.parse(url).host ?: "").lowercase()
    } catch (e: Exception) {
        ""
    }

    fun match(h: String, d: String) = h == d || h.endsWith(".$d")

    fun label(url: String): String {
        val h = host(url)
        return names.firstOrNull { match(h, it.first) }?.second ?: h.removePrefix("www.").ifEmpty { "?" }
    }

    private val urlRe = Regex("""https?://[^\s<>"'\[\]{}|\\^`]+""")
    fun extractUrls(text: String?): List<String> =
        urlRe.findAll(text ?: "").map { it.value.trimEnd('.', ',', ';', ':', '!', '?', ')') }.distinct().toList()

    private val mediaExts = setOf("gif", "webp", "png", "jpg", "jpeg", "mp4", "webm", "mov", "m4v", "avif")
    fun mediaExt(url: String): String? {
        val path = try { Uri.parse(url).path ?: "" } catch (e: Exception) { "" }
        val e = path.substringAfterLast('.', "").lowercase()
        return if (e in mediaExts) e else null
    }

    private val tweetRe = Regex("""/status(?:es)?/(\d+)""")
    fun tweetId(url: String): String? {
        val h = host(url)
        if (listOf("x.com", "twitter.com", "fxtwitter.com", "vxtwitter.com", "fixupx.com").none { match(h, it) }) return null
        return tweetRe.find(url)?.groupValues?.get(1)
    }

    private val giphyRe = Regex("""^/(?:gifs|stickers|media|embed)/(?:[^/]*-)?([A-Za-z0-9]{6,})(?:/|$)""")
    fun giphyId(url: String): String? {
        if (!match(host(url), "giphy.com")) return null
        val p = try { Uri.parse(url).path ?: "" } catch (e: Exception) { "" }
        return giphyRe.find(p)?.groupValues?.get(1)
    }

    private val pixivRe = Regex("""(?:artworks/|illust_id=|/i/)(\d+)""")
    fun pixivId(url: String): String? =
        if (match(host(url), "pixiv.net")) pixivRe.find(url)?.groupValues?.get(1) else null

    /** Sites ou une courte video muette est en fait un "GIF". */
    fun gifSite(label: String) = label in setOf("X", "Reddit", "Imgur", "Tenor", "Giphy", "Tumblr", "Bluesky", "Discord")
}

class ClipException(msg: String) : Exception(msg)
