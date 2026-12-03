package fr.clipdl.app

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Color as AColor
import android.net.Uri
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

/** Theme perso : une image choisie par l'utilisateur + deux couleurs tirees de l'image. */
data class CustomTheme(val id: String, val name: String, val file: String, val a1: Int, val a2: Int)

object ThemeStore {
    private fun dir(ctx: Context) = File(ctx.filesDir, "themes").apply { mkdirs() }

    fun list(ctx: Context): List<CustomTheme> {
        val raw = ctx.getSharedPreferences("clipdl", Context.MODE_PRIVATE).getString("customThemes", "[]") ?: "[]"
        return try {
            val arr = JSONArray(raw)
            (0 until arr.length()).map {
                val o = arr.getJSONObject(it)
                CustomTheme(o.getString("id"), o.optString("name"), o.getString("file"), o.optInt("a1"), o.optInt("a2"))
            }.filter { File(it.file).exists() }
        } catch (e: Exception) {
            emptyList()
        }
    }

    private fun save(ctx: Context, l: List<CustomTheme>) {
        val arr = JSONArray()
        l.forEach { arr.put(JSONObject().put("id", it.id).put("name", it.name).put("file", it.file).put("a1", it.a1).put("a2", it.a2)) }
        ctx.getSharedPreferences("clipdl", Context.MODE_PRIVATE).edit().putString("customThemes", arr.toString()).apply()
    }

    /** Copie l'image choisie (reduite a 1600 px max) et cree le theme. */
    fun add(ctx: Context, uri: Uri): CustomTheme {
        val cr = ctx.contentResolver
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        cr.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
        var s = 1
        while (bounds.outWidth / (s * 2) >= 1600 || bounds.outHeight / (s * 2) >= 1600) s *= 2
        val bmp = cr.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, BitmapFactory.Options().apply { inSampleSize = s }) }
            ?: throw ClipException("Image illisible")
        val id = "perso-" + System.currentTimeMillis()
        val f = File(dir(ctx), "$id.jpg")
        f.outputStream().use { bmp.compress(Bitmap.CompressFormat.JPEG, 88, it) }
        val (a1, a2) = accents(bmp)
        bmp.recycle()
        val t = CustomTheme(id, "Thème perso", f.absolutePath, a1, a2)
        save(ctx, list(ctx) + t)
        return t
    }

    fun remove(ctx: Context, id: String) {
        val l = list(ctx)
        l.firstOrNull { it.id == id }?.let { File(it.file).delete() }
        save(ctx, l.filterNot { it.id == id })
    }

    fun thumb(path: String, max: Int): Bitmap? {
        val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(path, o)
        var s = 1
        while (o.outWidth / (s * 2) >= max) s *= 2
        return BitmapFactory.decodeFile(path, BitmapFactory.Options().apply { inSampleSize = s })
    }

    /** Deux couleurs vives et de teintes differentes (meme methode que sur PC). */
    private fun accents(b: Bitmap): Pair<Int, Int> {
        val d1 = 0xFFFF5F6D.toInt(); val d2 = 0xFFFFB347.toInt()
        val score = DoubleArray(12); val rs = DoubleArray(12); val gs = DoubleArray(12); val bs = DoubleArray(12)
        val hsv = FloatArray(3)
        for (gy in 0 until 64) for (gx in 0 until 64) {
            val c = b.getPixel(gx * (b.width - 1) / 63, gy * (b.height - 1) / 63)
            AColor.colorToHSV(c, hsv)
            if (hsv[1] < .35f || hsv[2] < .4f) continue
            val k = (hsv[0] / 30f).toInt() % 12
            val w = (hsv[1] * hsv[2] * hsv[1]).toDouble()
            score[k] += w; rs[k] += AColor.red(c) * w; gs[k] += AColor.green(c) * w; bs[k] += AColor.blue(c) * w
        }
        val order = (0 until 12).sortedByDescending { score[it] }
        if (score[order[0]] == 0.0) return d1 to d2
        fun col(k: Int): Int {
            val n = score[k]
            fun f(v: Double) = minOf(255, (v / n * 1.08).toInt())
            return AColor.rgb(f(rs[k]), f(gs[k]), f(bs[k]))
        }
        val first = order[0]
        val second = order.drop(1).firstOrNull { val d = (it - first + 12) % 12; d in 2..10 && score[it] > 0 }
        return col(first) to (second?.let { col(it) } ?: d2)
    }
}
