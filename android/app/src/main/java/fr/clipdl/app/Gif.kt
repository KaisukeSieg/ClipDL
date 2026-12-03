package fr.clipdl.app

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.media.MediaMetadataRetriever
import java.io.BufferedOutputStream
import java.io.File
import java.io.OutputStream
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.roundToInt

/** Ecrit un GIF anime (palette globale de 256 couleurs, boucle infinie). */
class GifWriter(out: OutputStream, private val w: Int, private val h: Int, palette: IntArray) {
    private val o = BufferedOutputStream(out, 1 shl 16)

    init {
        o.write("GIF89a".toByteArray())
        short(w); short(h)
        o.write(0xF7); o.write(0); o.write(0) // table globale 256 couleurs
        for (i in 0 until 256) {
            val c = if (i < palette.size) palette[i] else 0
            o.write((c shr 16) and 0xFF); o.write((c shr 8) and 0xFF); o.write(c and 0xFF)
        }
        // NETSCAPE2.0 : boucle infinie
        o.write(0x21); o.write(0xFF); o.write(11); o.write("NETSCAPE2.0".toByteArray())
        o.write(3); o.write(1); short(0); o.write(0)
    }

    private fun short(v: Int) { o.write(v and 0xFF); o.write((v shr 8) and 0xFF) }

    fun frame(indices: ByteArray, delayCs: Int) {
        o.write(0x21); o.write(0xF9); o.write(4); o.write(0x04) // pas de transparence, "ne pas effacer"
        short(delayCs.coerceIn(2, 65535)); o.write(0); o.write(0)
        o.write(0x2C); short(0); short(0); short(w); short(h); o.write(0)
        Lzw(o).encode(indices)
    }

    fun finish() { o.write(0x3B); o.flush() }

    /** LZW au format GIF (calque sur l'encodeur de la bibliotheque standard Go). */
    private class Lzw(private val out: OutputStream) {
        private val block = ByteArray(255)
        private var blockLen = 0
        private var bits = 0
        private var nBits = 0
        private var width = 9
        private var hi = 257
        private var overflow = 512
        private val table = IntArray(4096 * 256)
        private val stamp = IntArray(4096 * 256)
        private var gen = 1

        private fun writeCode(c: Int) {
            bits = bits or (c shl nBits)
            nBits += width
            while (nBits >= 8) {
                byte(bits and 0xFF)
                bits = bits ushr 8
                nBits -= 8
            }
        }

        private fun byte(b: Int) {
            block[blockLen++] = b.toByte()
            if (blockLen == 255) flushBlock()
        }

        private fun flushBlock() {
            if (blockLen > 0) { out.write(blockLen); out.write(block, 0, blockLen); blockLen = 0 }
        }

        /** true si la table a ete videe (plus de codes). */
        private fun incHi(): Boolean {
            hi++
            if (hi == overflow) { width++; overflow = overflow shl 1 }
            if (hi == 4095) {
                writeCode(256)
                width = 9; hi = 257; overflow = 512; gen++
                return true
            }
            return false
        }

        fun encode(px: ByteArray) {
            out.write(8)
            writeCode(256)
            if (px.isEmpty()) { writeCode(257); finishBits(); return }
            var code = px[0].toInt() and 0xFF
            for (i in 1 until px.size) {
                val lit = px[i].toInt() and 0xFF
                val key = (code shl 8) or lit
                if (stamp[key] == gen) { code = table[key]; continue }
                writeCode(code)
                code = lit
                if (incHi()) continue
                stamp[key] = gen
                table[key] = hi
            }
            writeCode(code)
            incHi()
            writeCode(257)
            finishBits()
        }

        private fun finishBits() {
            if (nBits > 0) { byte(bits and 0xFF); bits = 0; nBits = 0 }
            flushBlock()
            out.write(0)
        }
    }
}

/** Palette 256 couleurs par "median cut" sur des images echantillons + table de correspondance rapide. */
class Palette(samples: List<Bitmap>) {
    val colors: IntArray
    private val lut = ByteArray(32768)

    init {
        val hist = IntArray(32768)
        for (b in samples) {
            val px = IntArray(b.width * b.height)
            b.getPixels(px, 0, b.width, 0, 0, b.width, b.height)
            for (c in px) hist[key(c)]++
        }
        val bins = (0 until 32768).filter { hist[it] > 0 }.toMutableList()
        val boxes = mutableListOf(bins)
        while (boxes.size < 256) {
            // boite la plus "lourde" et la plus etendue
            var best = -1; var bestScore = -1L
            for ((i, bx) in boxes.withIndex()) {
                if (bx.size < 2) continue
                val r = range(bx)
                val score = r.second.toLong() * bx.sumOf { hist[it].toLong() }
                if (score > bestScore) { bestScore = score; best = i }
            }
            if (best < 0) break
            val bx = boxes.removeAt(best)
            val ch = range(bx).first
            bx.sortBy { comp(it, ch) }
            val total = bx.sumOf { hist[it].toLong() }
            var acc = 0L
            var cut = 1
            for ((i, b) in bx.withIndex()) {
                acc += hist[b]
                if (acc * 2 >= total) { cut = (i + 1).coerceIn(1, bx.size - 1); break }
            }
            boxes.add(bx.subList(0, cut).toMutableList())
            boxes.add(bx.subList(cut, bx.size).toMutableList())
        }
        colors = IntArray(256)
        for ((i, bx) in boxes.withIndex()) {
            var r = 0L; var g = 0L; var bl = 0L; var n = 0L
            for (b in bx) {
                val c = hist[b].toLong()
                r += (comp(b, 0) * 8 + 4) * c; g += (comp(b, 1) * 8 + 4) * c; bl += (comp(b, 2) * 8 + 4) * c; n += c
            }
            if (n > 0) colors[i] = ((r / n).toInt() shl 16) or ((g / n).toInt() shl 8) or (bl / n).toInt()
        }
        val count = max(1, boxes.size)
        for (k in 0 until 32768) {
            val r = comp(k, 0) * 8 + 4; val g = comp(k, 1) * 8 + 4; val b = comp(k, 2) * 8 + 4
            var bestI = 0; var bestD = Int.MAX_VALUE
            for (i in 0 until count) {
                val c = colors[i]
                val dr = r - ((c shr 16) and 0xFF); val dg = g - ((c shr 8) and 0xFF); val db = b - (c and 0xFF)
                val d = 2 * dr * dr + 4 * dg * dg + 3 * db * db
                if (d < bestD) { bestD = d; bestI = i }
            }
            lut[k] = bestI.toByte()
        }
    }

    private fun key(c: Int) = (((c shr 19) and 31) shl 10) or (((c shr 11) and 31) shl 5) or ((c shr 3) and 31)
    private fun comp(k: Int, ch: Int) = when (ch) { 0 -> (k shr 10) and 31; 1 -> (k shr 5) and 31; else -> k and 31 }
    private fun range(bx: List<Int>): Pair<Int, Int> {
        var best = 0; var bestR = -1
        for (ch in 0..2) {
            var lo = 31; var hi = 0
            for (b in bx) { val v = comp(b, ch); if (v < lo) lo = v; if (v > hi) hi = v }
            if (hi - lo > bestR) { bestR = hi - lo; best = ch }
        }
        return best to bestR
    }

    fun map(b: Bitmap): ByteArray {
        val px = IntArray(b.width * b.height)
        b.getPixels(px, 0, b.width, 0, 0, b.width, b.height)
        return ByteArray(px.size) { lut[key(px[it])] }
    }
}

object GifMaker {
    private fun scaled(b: Bitmap, maxW: Int): Bitmap {
        if (b.width <= maxW) return b
        val h = (b.height * maxW.toFloat() / b.width).roundToInt().coerceAtLeast(1)
        return Bitmap.createScaledBitmap(b, maxW, h, true)
    }

    /** Video courte (ex. "GIF" de X) -> vrai GIF. */
    fun fromVideo(input: File, out: File, maxW: Int = 540, maxFps: Float = 25f, progress: (Float) -> Unit = {}) {
        val mmr = MediaMetadataRetriever()
        try {
            mmr.setDataSource(input.absolutePath)
            val durMs = mmr.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION)?.toLongOrNull() ?: 0L
            val count = mmr.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_FRAME_COUNT)?.toIntOrNull() ?: 0
            if (durMs <= 0) throw ClipException("vidéo illisible")
            val srcFps = if (count > 0) count * 1000f / durMs else 25f
            val step = max(1, ceil(srcFps / maxFps).toInt())
            val delayCs = max(2, (100f * step / srcFps).roundToInt())
            val indices: List<Int> = if (count > 0) (0 until count step step).toList() else emptyList()
            val n = if (count > 0) indices.size else (durMs * maxFps / 1000f).toInt().coerceAtLeast(1)

            fun frameAt(i: Int): Bitmap? =
                if (count > 0) mmr.getFrameAtIndex(indices[i])
                else mmr.getFrameAtTime(i * 1_000_000L / maxFps.toLong(), MediaMetadataRetriever.OPTION_CLOSEST)

            val sampleIdx = listOf(0, n / 4, n / 2, 3 * n / 4, n - 1).distinct().filter { it in 0 until n }
            val samples = sampleIdx.mapNotNull { frameAt(it)?.let { b -> scaled(b, maxW) } }
            if (samples.isEmpty()) throw ClipException("aucune image dans la vidéo")
            val pal = Palette(samples)
            val w = samples[0].width; val h = samples[0].height
            out.outputStream().use { os ->
                val gw = GifWriter(os, w, h, pal.colors)
                for (i in 0 until n) {
                    val b = frameAt(i) ?: continue
                    var s = scaled(b, maxW)
                    if (s.width != w || s.height != h) s = Bitmap.createScaledBitmap(s, w, h, true)
                    gw.frame(pal.map(s), delayCs)
                    if (s !== b) s.recycle()
                    b.recycle()
                    progress((i + 1) * 100f / n)
                }
                gw.finish()
            }
        } finally {
            mmr.release()
        }
    }

    /** Images (ugoira Pixiv) + delais en ms -> GIF au timing exact. */
    fun fromFrames(frames: List<File>, delaysMs: List<Int>, out: File, maxW: Int = 1000, progress: (Float) -> Unit = {}) {
        if (frames.isEmpty()) throw ClipException("aucune image dans l'animation")
        fun load(f: File): Bitmap = scaled(BitmapFactory.decodeFile(f.absolutePath) ?: throw ClipException("image illisible"), maxW)
        val sampleIdx = listOf(0, frames.size / 3, 2 * frames.size / 3, frames.size - 1).distinct()
        val samples = sampleIdx.map { load(frames[it]) }
        val pal = Palette(samples)
        val w = samples[0].width; val h = samples[0].height
        out.outputStream().use { os ->
            val gw = GifWriter(os, w, h, pal.colors)
            frames.forEachIndexed { i, f ->
                var b = load(f)
                if (b.width != w || b.height != h) b = Bitmap.createScaledBitmap(b, w, h, true)
                gw.frame(pal.map(b), ((delaysMs.getOrElse(i) { 100 } + 5) / 10))
                b.recycle()
                progress((i + 1) * 100f / frames.size)
            }
            gw.finish()
        }
    }
}
