package fr.clipdl.app

import android.content.Intent
import android.os.Bundle
import android.webkit.CookieManager
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView

/** "Partager -> KasumiDL" : lance le telechargement tout de suite (ou propose le format). */
class ShareActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val text = listOfNotNull(intent.getStringExtra(Intent.EXTRA_TEXT), intent.getStringExtra(Intent.EXTRA_SUBJECT)).joinToString(" ")
        val url = Sites.extractUrls(text).firstOrNull()
        if (url == null) {
            Toast.makeText(this, "KasumiDL : aucun lien trouvé", Toast.LENGTH_SHORT).show()
            finish(); return
        }
        if (!Prefs(this).askFormat) { go(url, Fmt.AUTO); return }
        val th = Prefs(this).theme
        Ui.apply(th, ThemeStore.list(this).firstOrNull { it.id == th })
        setContent {
            Box(Modifier.fillMaxSize().clickable { finish() }, contentAlignment = Alignment.BottomCenter) {
                Column(
                    Modifier.fillMaxWidth().clip(RoundedCornerShape(topStart = 22.dp, topEnd = 22.dp))
                        .background(Ui.bg).background(Ui.panel).clickable(enabled = false) {}.padding(20.dp),
                ) {
                    Text("Télécharger avec KasumiDL", color = Ui.text, fontWeight = FontWeight.SemiBold, fontSize = 17.sp)
                    Text(Sites.label(url) + " · " + url, color = Ui.muted, fontSize = 12.sp, maxLines = 1)
                    Spacer(Modifier.height(14.dp))
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Fmt.entries.forEach { f ->
                            Box(
                                Modifier.weight(1f).clip(RoundedCornerShape(12.dp))
                                    .background(if (f == Fmt.AUTO) Ui.grad else Ui.chipBrush)
                                    .clickable { go(url, f) }.padding(vertical = 14.dp),
                                contentAlignment = Alignment.Center,
                            ) { Text(f.label, color = Color.White, fontWeight = FontWeight.SemiBold) }
                        }
                    }
                    Spacer(Modifier.height(6.dp))
                }
            }
        }
    }

    private fun go(url: String, fmt: Fmt) {
        val added = DownloadService.enqueue(this, url, fmt)
        Toast.makeText(this, if (added) "KasumiDL : téléchargement lancé ↓" else "KasumiDL : déjà dans la liste", Toast.LENGTH_SHORT).show()
        finish()
    }
}

/** Connexion a un site dans l'appli (Pixiv, Instagram, X) : les cookies servent ensuite aux telechargements. */
class LoginActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val url = intent.getStringExtra("url") ?: "https://accounts.pixiv.net/login"
        val name = intent.getStringExtra("name") ?: "Pixiv"
        CookieManager.getInstance().setAcceptCookie(true)
        setContent {
            Column(Modifier.fillMaxSize().background(Ui.bg)) {
                Row(Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("Connexion à $name", color = Ui.text, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f).padding(start = 8.dp))
                    TextButton(onClick = {
                        CookieManager.getInstance().flush()
                        val ok = Engine.connected(name)
                        Toast.makeText(this@LoginActivity, if (ok) "$name : connecté ✓" else "$name : pas encore connecté", Toast.LENGTH_SHORT).show()
                        finish()
                    }) { Text("Terminé", color = Ui.accent, fontWeight = FontWeight.SemiBold) }
                }
                AndroidView(modifier = Modifier.fillMaxSize(), factory = { ctx ->
                    WebView(ctx).apply {
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.userAgentString = Net.UA
                        CookieManager.getInstance().setAcceptThirdPartyCookies(this, true)
                        webViewClient = WebViewClient()
                        loadUrl(url)
                    }
                })
            }
        }
    }
}
