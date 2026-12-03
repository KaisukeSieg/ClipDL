package fr.clipdl.app

import java.io.File
import java.net.HttpURLConnection
import java.net.URL

object Net {
    const val UA = "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"

    private fun open(url: String, headers: Map<String, String>): HttpURLConnection {
        val c = URL(url).openConnection() as HttpURLConnection
        c.instanceFollowRedirects = true
        c.connectTimeout = 20_000
        c.readTimeout = 60_000
        c.setRequestProperty("User-Agent", UA)
        headers.forEach { (k, v) -> c.setRequestProperty(k, v) }
        return c
    }

    fun text(url: String, headers: Map<String, String> = emptyMap(), max: Int = 8 shl 20): String {
        val c = open(url, headers)
        try {
            if (c.responseCode != 200) throw ClipException("HTTP ${c.responseCode}")
            val bytes = c.inputStream.use { it.readNBytes(max) }
            return String(bytes, Charsets.UTF_8)
        } finally {
            c.disconnect()
        }
    }

    fun bytes(url: String, headers: Map<String, String> = emptyMap(), max: Int = 20 shl 20): ByteArray {
        val c = open(url, headers)
        try {
            if (c.responseCode != 200) throw ClipException("HTTP ${c.responseCode}")
            return c.inputStream.use { it.readNBytes(max) }
        } finally {
            c.disconnect()
        }
    }

    /** Telecharge dans [dir]/[base].ext (extension deduite du type) et renvoie le fichier. */
    fun download(
        url: String, dir: File, base: String, headers: Map<String, String> = emptyMap(),
        forceExt: String? = null,
        progress: (Float) -> Unit = {},
    ): File {
        val c = open(url, headers)
        try {
            if (c.responseCode != 200) throw ClipException("HTTP ${c.responseCode}")
            val ext = forceExt ?: extFromType(c.contentType) ?: Sites.mediaExt(url)?.let { if (it == "jpeg") "jpg" else it }
                ?: throw ClipException("Ce lien n'est pas une image ni une vidéo.")
            dir.mkdirs()
            val out = File(dir, "$base.$ext")
            val total = c.contentLengthLong
            var done = 0L
            var last = 0L
            c.inputStream.use { input ->
                out.outputStream().use { o ->
                    val buf = ByteArray(256 * 1024)
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        o.write(buf, 0, n)
                        done += n
                        val now = System.currentTimeMillis()
                        if (total > 0 && now - last > 200) {
                            progress(done * 100f / total)
                            last = now
                        }
                    }
                }
            }
            return out
        } finally {
            c.disconnect()
        }
    }

    fun extFromType(ct: String?): String? = when (ct?.substringBefore(';')?.trim()?.lowercase()) {
        "image/gif" -> "gif"
        "image/webp" -> "webp"
        "image/png", "image/apng" -> "png"
        "image/jpeg" -> "jpg"
        "image/avif" -> "avif"
        "video/mp4" -> "mp4"
        "video/webm" -> "webm"
        "video/quicktime" -> "mov"
        else -> null
    }

    private val bad = Regex("""[<>:"/\\|?*\u0000-\u001f]+""")
    fun safeName(s: String, max: Int = 90): String {
        var t = s.replace(bad, " ").split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")
        if (t.length > max) t = t.substring(0, max)
        t = t.trim(' ', '.')
        return t.ifEmpty { "media" }
    }
}
