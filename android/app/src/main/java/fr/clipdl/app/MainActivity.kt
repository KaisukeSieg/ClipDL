package fr.clipdl.app

import android.Manifest
import android.content.ClipboardManager
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.util.LruCache
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

object Ui {
    var bg = Color(0xFF120A11)
    var panel = Color(0xFF1D1119)
    var panel2 = Color(0xFF2A1826)
    var line = Color(0xFF3B2333)
    var text = Color(0xFFF4ECE4)
    var muted = Color(0xFFA8909F)
    var ok = Color(0xFF1FB5A8)
    val err = Color(0xFFF87171)
    var accent = Color(0xFFF07A1E)
    var progress = Color(0xFFF07A1E)
    var grad: Brush = Brush.linearGradient(listOf(Color(0xFFB3214F), Color(0xFFF07A1E)))
    val chipBrush get() = SolidColor(panel2)
    var theme = "sieste"

    /** "sieste" : Sieste de couple ; "duo" : sobre ; "perso-…" : image choisie par l'utilisateur. */
    fun apply(t: String, custom: CustomTheme? = null) {
        theme = t
        if (custom != null) {
            bg = Color(0xFF0A0C10); panel = Color(0x9E12101C); panel2 = Color(0xA6282436); line = Color(0x24FFFFFF)
            text = Color(0xFFF6F2EA); muted = Color(0xFFC7C2B8); ok = Color(0xFF7DE3C8)
            accent = Color(custom.a2); progress = Color(custom.a2)
            grad = Brush.linearGradient(listOf(Color(custom.a1), Color(custom.a2)))
        } else if (t == "sieste") {
            bg = Color(0xFF0A0C10); panel = Color(0x9E12101C); panel2 = Color(0xA6282436); line = Color(0x24FFFFFF)
            text = Color(0xFFF6F2EA); muted = Color(0xFFC7C2B8); ok = Color(0xFF8BE38B); accent = Color(0xFFFFB25B)
            progress = Color(0xFFFFB25B)
            grad = Brush.linearGradient(listOf(Color(0xFFF07A1E), Color(0xFF7B3FC4))) // veste orange de Beatrix -> violet de Kasumi
        } else {
            bg = Color(0xFF120A11); panel = Color(0xFF1D1119); panel2 = Color(0xFF2A1826); line = Color(0xFF3B2333)
            text = Color(0xFFF4ECE4); muted = Color(0xFFA8909F); ok = Color(0xFF1FB5A8); accent = Color(0xFFF07A1E)
            progress = Color(0xFFF07A1E)
            grad = Brush.linearGradient(listOf(Color(0xFFB3214F), Color(0xFFF07A1E)))
        }
    }

    fun badge(site: String): Brush = when (site) {
        "X" -> SolidColor(Color.Black)
        "Instagram" -> Brush.linearGradient(listOf(Color(0xFFF58529), Color(0xFFDD2A7B), Color(0xFF8134AF)))
        "TikTok" -> SolidColor(Color(0xFF111111))
        "YouTube" -> SolidColor(Color(0xFFE01B1B))
        "Pixiv" -> SolidColor(Color(0xFF0096FA))
        "Giphy", "Tenor" -> Brush.linearGradient(listOf(Color(0xFF00CCFF), Color(0xFF9933FF)))
        else -> SolidColor(panel2)
    }
}

/** Petites miniatures (avec Referer pour Pixiv). */
object Thumbs {
    private val cache = LruCache<String, ImageBitmap>(60)
    suspend fun load(url: String): ImageBitmap? = cache.get(url) ?: withContext(Dispatchers.IO) {
        try {
            val hdr = if (Sites.match(Sites.host(url), "pximg.net")) Pixiv.headers(null) else emptyMap()
            val bytes = Net.bytes(url, hdr, 8 shl 20)
            val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            BitmapFactory.decodeByteArray(bytes, 0, bytes.size, o)
            var s = 1
            while (o.outWidth / (s * 2) >= 160 && o.outHeight / (s * 2) >= 160) s *= 2
            val b = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = s })
            b?.asImageBitmap()?.also { cache.put(url, it) }
        } catch (e: Exception) {
            null
        }
    }
}

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        if (Build.VERSION.SDK_INT >= 33) requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        handle(intent)
        setContent { Screen() }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(i: Intent?) {
        if (i?.action == Intent.ACTION_SEND) {
            Sites.extractUrls(i.getStringExtra(Intent.EXTRA_TEXT)).firstOrNull()?.let { DownloadService.enqueue(this, it, Fmt.AUTO) }
        }
    }

    private fun clipboardText(): String =
        (getSystemService(CLIPBOARD_SERVICE) as ClipboardManager).primaryClip?.getItemAt(0)?.coerceToText(this)?.toString() ?: ""

    private fun open(f: Saved) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(Uri.parse(f.uri), f.mime).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
        } catch (e: Exception) {
            Toast.makeText(this, "Aucune appli pour ouvrir ce fichier", Toast.LENGTH_SHORT).show()
        }
    }

    @Composable
    private fun Screen() {
        val jobs by Jobs.list.collectAsState()
        val status by Engine.status.collectAsState()
        val prefs = remember { Prefs(this) }
        var theme by remember { mutableStateOf(prefs.theme) }
        var customs by remember { mutableStateOf(ThemeStore.list(this)) }
        val custom = customs.firstOrNull { it.id == theme }
        Ui.apply(theme, custom)
        val customBg = remember(custom?.file) { custom?.let { ThemeStore.thumb(it.file, 1600)?.asImageBitmap() } }
        var input by remember { mutableStateOf("") }
        var fmt by remember { mutableStateOf(Fmt.AUTO) }
        var showSettings by remember { mutableStateOf(false) }
        val upd by Updater.available.collectAsState()
        val updState by Updater.state.collectAsState()
        val updPct by Updater.pct.collectAsState()
        val scope = androidx.compose.runtime.rememberCoroutineScope()
        LaunchedEffect(Unit) { Updater.check(this@MainActivity) }

        fun submit(text: String) {
            val urls = Sites.extractUrls(text)
            if (urls.isEmpty()) { Toast.makeText(this, "Aucun lien trouvé", Toast.LENGTH_SHORT).show(); return }
            val n = urls.count { DownloadService.enqueue(this, it, fmt) }
            if (n == 0) Toast.makeText(this, "Déjà dans la liste", Toast.LENGTH_SHORT).show()
            input = ""
        }

        Box(Modifier.fillMaxSize().background(Ui.bg)) {
        if (theme == "sieste" || customBg != null) {
            if (customBg != null) Image(customBg, null, contentScale = ContentScale.Crop,
                alignment = androidx.compose.ui.BiasAlignment(0f, -0.35f), modifier = Modifier.fillMaxSize())
            else Image(androidx.compose.ui.res.painterResource(R.drawable.theme_sieste), null, contentScale = ContentScale.Crop,
                alignment = androidx.compose.ui.BiasAlignment(0f, -0.35f), modifier = Modifier.fillMaxSize())
            Box(Modifier.fillMaxSize().background(Brush.verticalGradient(
                0f to Color(0xA60A0C10), 0.16f to Color(0x590A0C10), 0.38f to Color(0xA60A0C10), 0.7f to Color(0xE00A0C10), 1f to Color(0xF20A0C10))))
        } else {
            Box(Modifier.fillMaxSize().background(Brush.radialGradient(listOf(Color(0x2EB3214F), Color.Transparent),
                center = androidx.compose.ui.geometry.Offset(0f, 0f), radius = 900f)))
        }
        Column(Modifier.fillMaxSize().systemBarsPadding().imePadding()) {
            // en-tete
            Row(Modifier.fillMaxWidth().padding(16.dp, 12.dp, 16.dp, 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(42.dp).clip(RoundedCornerShape(13.dp))
                    .background(Brush.linearGradient(listOf(Color(0xFF2A1826), Color(0xFF3D1A2A)))).border(1.dp, Color(0xFF5A3049), RoundedCornerShape(13.dp)),
                    contentAlignment = Alignment.Center) {
                    Image(androidx.compose.ui.res.painterResource(R.drawable.chibi), null, modifier = Modifier.size(40.dp))
                }
                Column(Modifier.padding(start = 10.dp)) {
                    Text("KasumiDL", color = Ui.text, fontWeight = FontWeight.SemiBold, fontSize = 19.sp)
                    Text("Béatrix & Kasumi edition", color = Ui.muted, fontSize = 11.sp)
                }
                Spacer(Modifier.weight(1f))
                Text(status, color = Ui.muted, fontSize = 11.5.sp, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.width(150.dp).clip(RoundedCornerShape(50)).background(Ui.panel).padding(horizontal = 10.dp, vertical = 5.dp))
                Text("⚙", color = Ui.text, fontSize = 20.sp, modifier = Modifier.padding(start = 8.dp).clickable { showSettings = !showSettings }.padding(6.dp))
            }

            // mise a jour disponible
            upd?.let { r ->
                Row(Modifier.padding(16.dp, 10.dp, 16.dp, 0.dp).fillMaxWidth().clip(RoundedCornerShape(14.dp))
                    .background(Brush.linearGradient(listOf(Color(0xFF3D1022), Color(0xFF4A2112)))).padding(12.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Text("✨", fontSize = 20.sp)
                    Column(Modifier.weight(1f).padding(horizontal = 10.dp)) {
                        Text("KasumiDL ${r.version} est disponible", color = Ui.text, fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
                        val sub = when {
                            updState == "download" -> "Téléchargement… ${updPct.toInt()} %"
                            updState == "install" -> "Confirme l'installation…"
                            updState == "perm" -> "Autorise KasumiDL à installer des applis, puis reviens et retouche « Mettre à jour »."
                            updState.startsWith("error:") -> "Échec : " + updState.removePrefix("error:")
                            else -> r.notes.lines().firstOrNull { it.isNotBlank() } ?: ""
                        }
                        Text(sub, color = Color(0xFFF3D3C0), fontSize = 12.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                    if (updState != "download" && updState != "install") {
                        Text("Mettre à jour", color = Color.White, fontWeight = FontWeight.SemiBold, fontSize = 13.sp,
                            modifier = Modifier.clip(RoundedCornerShape(10.dp)).background(Ui.grad)
                                .clickable { scope.launch { Updater.install(this@MainActivity) } }.padding(horizontal = 12.dp, vertical = 8.dp))
                    }
                }
            }

            // saisie
            Column(Modifier.padding(16.dp, 10.dp, 16.dp, 0.dp)) {
                Box(Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Ui.panel).border(1.dp, Ui.line, RoundedCornerShape(14.dp)).padding(14.dp)) {
                    if (input.isEmpty()) Text("Colle un lien : X, Insta, TikTok, Pixiv, YouTube…", color = Color(0xFF7F6372), fontSize = 14.5.sp)
                    BasicTextField(input, { input = it }, textStyle = TextStyle(color = Ui.text, fontSize = 14.5.sp),
                        cursorBrush = SolidColor(Ui.accent), modifier = Modifier.fillMaxWidth())
                }
                Spacer(Modifier.height(8.dp))
                Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Fmt.entries.forEach { f ->
                        Text(f.label, color = Color.White, fontSize = 13.sp, fontWeight = FontWeight.Medium,
                            modifier = Modifier.clip(RoundedCornerShape(50)).background(if (f == fmt) Ui.grad else Ui.chipBrush)
                                .clickable { fmt = f }.padding(horizontal = 14.dp, vertical = 7.dp))
                    }
                }
                Spacer(Modifier.height(8.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Box(Modifier.weight(1f).clip(RoundedCornerShape(12.dp)).background(Ui.chipBrush).clickable { submit(clipboardText()) }.padding(vertical = 12.dp),
                        contentAlignment = Alignment.Center) { Text("Coller et télécharger", color = Ui.text, fontWeight = FontWeight.Medium) }
                    Box(Modifier.weight(1f).clip(RoundedCornerShape(12.dp)).background(Ui.grad).clickable { submit(input) }.padding(vertical = 12.dp),
                        contentAlignment = Alignment.Center) { Text("Télécharger", color = Color.White, fontWeight = FontWeight.SemiBold) }
                }
                Text("Astuce : depuis X, Instagram, TikTok, Pixiv… appuie sur Partager → KasumiDL.", color = Ui.muted, fontSize = 12.sp,
                    modifier = Modifier.padding(top = 8.dp))
            }

            if (showSettings) Settings(prefs, theme, customs, { customs = ThemeStore.list(this@MainActivity) }) { theme = it; prefs.theme = it }

            // liste
            if (jobs.isEmpty() && !showSettings) {
                Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
                    Text("Aucune vidéo pour l'instant.\nPartage un lien vers KasumiDL ou colle-le ci-dessus.", color = Ui.muted, fontSize = 13.5.sp)
                }
            } else {
                LazyColumn(Modifier.fillMaxSize().padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    item { Spacer(Modifier.height(6.dp)) }
                    if (jobs.any { it.status == "done" || it.status == "canceled" }) item {
                        Text("Vider les terminés", color = Ui.accent, fontSize = 12.5.sp, modifier = Modifier.clickable { Jobs.clearFinished() }.padding(4.dp))
                    }
                    items(jobs.reversed(), key = { it.id }) { j -> JobRow(j) }
                    item { Spacer(Modifier.height(20.dp)) }
                }
            }
        }
        }
    }

    @Composable
    private fun Settings(prefs: Prefs, theme: String, customs: List<CustomTheme>, onCustoms: () -> Unit, onTheme: (String) -> Unit) {
        val tscope = androidx.compose.runtime.rememberCoroutineScope()
        val picker = androidx.activity.compose.rememberLauncherForActivityResult(
            androidx.activity.result.contract.ActivityResultContracts.PickVisualMedia(),
        ) { uri ->
            if (uri != null) tscope.launch {
                try {
                    val t = withContext(Dispatchers.IO) { ThemeStore.add(this@MainActivity, uri) }
                    onCustoms(); onTheme(t.id)
                } catch (e: Exception) {
                    Toast.makeText(this@MainActivity, "Image illisible", Toast.LENGTH_SHORT).show()
                }
            }
        }
        var ask by remember { mutableStateOf(prefs.askFormat) }
        var site by remember { mutableStateOf(prefs.sortSite) }
        var gif by remember { mutableStateOf(prefs.autoGif) }
        var refresh by remember { mutableStateOf(0) }
        Column(Modifier.padding(16.dp, 12.dp, 16.dp, 0.dp).clip(RoundedCornerShape(14.dp)).background(Ui.panel).padding(14.dp)) {
            Text("Thème", color = Ui.text, fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
            Spacer(Modifier.height(8.dp))
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                val cards = listOf("sieste" to "Sieste de couple", "duo" to "Duo sobre") + customs.mapIndexed { i, c -> c.id to "Perso ${i + 1}" }
                cards.forEach { (id, name) ->
                    Box(Modifier.width(118.dp)) {
                        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp))
                            .border(2.dp, if (theme == id) Ui.accent else Ui.line, RoundedCornerShape(12.dp))
                            .clickable { onTheme(id) }) {
                            val c = customs.firstOrNull { it.id == id }
                            if (c != null) {
                                val th = remember(c.file) { ThemeStore.thumb(c.file, 300)?.asImageBitmap() }
                                if (th != null) Image(th, null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxWidth().height(70.dp))
                                else Box(Modifier.fillMaxWidth().height(70.dp).background(Ui.panel2))
                            } else if (id == "sieste") Image(androidx.compose.ui.res.painterResource(R.drawable.theme_sieste_thumb), null,
                                contentScale = ContentScale.Crop, modifier = Modifier.fillMaxWidth().height(70.dp))
                            else Box(Modifier.fillMaxWidth().height(70.dp).background(Brush.linearGradient(listOf(Color(0xFF3D1226), Color(0xFF120A11), Color(0xFF4A2112)))))
                            Text(name, color = Ui.text, fontSize = 12.5.sp, fontWeight = FontWeight.Medium, modifier = Modifier.padding(8.dp))
                        }
                        if (id.startsWith("perso-")) Text("✕", color = Color.White, fontSize = 12.sp,
                            modifier = Modifier.align(Alignment.TopEnd).padding(4.dp).clip(RoundedCornerShape(50)).background(Color(0xAA000000))
                                .clickable {
                                    ThemeStore.remove(this@MainActivity, id); onCustoms()
                                    if (theme == id) onTheme("sieste")
                                }.padding(horizontal = 7.dp, vertical = 3.dp))
                    }
                }
                // bouton + : n'importe quelle image devient un theme
                Column(Modifier.width(118.dp).clip(RoundedCornerShape(12.dp)).border(2.dp, Ui.line, RoundedCornerShape(12.dp))
                    .clickable { picker.launch(androidx.activity.result.PickVisualMediaRequest(androidx.activity.result.contract.ActivityResultContracts.PickVisualMedia.ImageOnly)) }) {
                    Box(Modifier.fillMaxWidth().height(70.dp).background(Ui.panel2), contentAlignment = Alignment.Center) {
                        Text("+", color = Ui.text, fontSize = 34.sp)
                    }
                    Text("Ajouter", color = Ui.text, fontSize = 12.5.sp, fontWeight = FontWeight.Medium, modifier = Modifier.padding(8.dp))
                }
            }
            Spacer(Modifier.height(12.dp))
            Text("Comptes (pour le R-18 Pixiv, Instagram, X…)", color = Ui.text, fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
            Spacer(Modifier.height(8.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                listOf(
                    "Pixiv" to "https://accounts.pixiv.net/login",
                    "Instagram" to "https://www.instagram.com/accounts/login/",
                    "X" to "https://x.com/i/flow/login",
                ).forEach { (name, url) ->
                    val ok = remember(refresh) { Engine.connected(name) }
                    Text((if (ok) "✓ " else "") + name, color = Color.White, fontSize = 13.sp,
                        modifier = Modifier.clip(RoundedCornerShape(50)).background(if (ok) Ui.badge(name) else Ui.chipBrush)
                            .clickable { startActivity(Intent(this@MainActivity, LoginActivity::class.java).putExtra("url", url).putExtra("name", name)) }
                            .padding(horizontal = 13.dp, vertical = 7.dp))
                }
                Text("↻", color = Ui.muted, modifier = Modifier.clickable { refresh++ }.padding(7.dp))
            }
            Spacer(Modifier.height(10.dp))
            Toggle("Demander le format quand je partage", ask) { ask = it; prefs.askFormat = it }
            Toggle("GIF de X, Reddit… en vrai .gif (Auto)", gif) { gif = it; prefs.autoGif = it }
            Toggle("Sous-dossier par site (X, Pixiv…)", site) { site = it; prefs.sortSite = it }
            Text("Rangement : Images/ClipDL/GIF, Vidéos (Movies)/ClipDL/MP4, Musique/ClipDL/MP3…", color = Ui.muted, fontSize = 12.sp, modifier = Modifier.padding(top = 6.dp))
            val scope = androidx.compose.runtime.rememberCoroutineScope()
            Text("Version ${Updater.installedVersion(this@MainActivity)} · Rechercher une mise à jour", color = Ui.accent, fontSize = 12.5.sp,
                modifier = Modifier.padding(top = 10.dp).clickable {
                    scope.launch {
                        val found = Updater.check(this@MainActivity, force = true)
                        if (!found) Toast.makeText(this@MainActivity, "KasumiDL est à jour ✓", Toast.LENGTH_SHORT).show()
                    }
                })
        }
    }

    @Composable
    private fun Toggle(label: String, value: Boolean, onChange: (Boolean) -> Unit) {
        Row(Modifier.fillMaxWidth().clickable { onChange(!value) }.padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(label, color = Ui.text, fontSize = 13.5.sp, modifier = Modifier.weight(1f))
            Switch(value, onChange, colors = SwitchDefaults.colors(checkedTrackColor = Color(0xFFB3214F), checkedThumbColor = Color.White))
        }
    }

    @Composable
    private fun JobRow(j: Job) {
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(15.dp)).background(Ui.panel).border(1.dp, Ui.line, RoundedCornerShape(15.dp))
                .clickable(enabled = j.status == "done") { j.files.lastOrNull()?.let { open(it) } }.padding(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            var bmp by remember(j.thumb) { mutableStateOf<ImageBitmap?>(null) }
            LaunchedEffect(j.thumb) { if (j.thumb.isNotEmpty()) bmp = Thumbs.load(j.thumb) }
            Box(Modifier.size(56.dp).clip(RoundedCornerShape(11.dp)).background(Ui.badge(j.site)), contentAlignment = Alignment.Center) {
                val b = bmp
                if (b != null) Image(b, null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
                else Text(j.site.take(2).uppercase(), color = Color.White, fontWeight = FontWeight.Bold, fontSize = 13.sp)
            }
            Column(Modifier.weight(1f).padding(start = 12.dp)) {
                Text(j.title.ifEmpty { j.url }, color = Ui.text, fontWeight = FontWeight.Medium, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                val state = when (j.status) {
                    "pending" -> "En attente"
                    "running" -> when (j.phase) {
                        "gif" -> "Conversion en GIF… ${if (j.pct >= 0) j.pct.toInt().toString() + " %" else ""}"
                        "save" -> "Enregistrement…"
                        else -> if (j.pct >= 0) "${j.pct.toInt()} %" else "Analyse…"
                    }
                    "done" -> "Terminé ✓ · " + (j.files.lastOrNull()?.folder ?: "")
                    "error" -> "Erreur"
                    else -> "Annulé"
                }
                val col = when (j.status) { "done" -> Ui.ok; "error" -> Ui.err; else -> Ui.muted }
                Text(listOfNotNull(j.site, j.uploader.takeIf { it.isNotEmpty() }?.let { "@$it" }, if (j.format != Fmt.AUTO) j.format.label else null, state).joinToString(" · "),
                    color = col, fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (j.active) {
                    Spacer(Modifier.height(6.dp))
                    if (j.pct >= 0) LinearProgressIndicator(progress = { j.pct / 100f }, modifier = Modifier.fillMaxWidth().height(4.dp), color = Ui.progress, trackColor = Ui.line)
                    else LinearProgressIndicator(modifier = Modifier.fillMaxWidth().height(4.dp), color = Ui.progress, trackColor = Ui.line)
                }
                if (j.status == "error") Text(j.err, color = Color(0xFFFCA5A5), fontSize = 12.sp, modifier = Modifier.padding(top = 4.dp))
            }
            Column(horizontalAlignment = Alignment.End) {
                when {
                    j.active -> Act("✕") { DownloadService.cancel(this@MainActivity, j.id) }
                    j.status == "error" || j.status == "canceled" -> {
                        Act("↻") { DownloadService.retry(this@MainActivity, j.id) }
                        Act("🗑") { Jobs.remove(j.id) }
                    }
                    else -> Act("🗑") { Jobs.remove(j.id) }
                }
            }
        }
    }

    @Composable
    private fun Act(label: String, onClick: () -> Unit) {
        Text(label, color = Ui.muted, fontSize = 17.sp, modifier = Modifier.clip(RoundedCornerShape(10.dp)).clickable(onClick = onClick).padding(horizontal = 10.dp, vertical = 6.dp))
    }
}
