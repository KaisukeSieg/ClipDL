package fr.clipdl.app

import android.annotation.SuppressLint
import android.graphics.Bitmap
import android.net.Uri
import android.os.Bundle
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.webkit.WebSettingsCompat
import androidx.webkit.WebViewFeature

/** Connexion a un site dans l'appli (Pixiv, Instagram, X) : les cookies servent ensuite aux telechargements. */
class LoginActivity : ComponentActivity() {
    private var web: WebView? = null
    private var loadPct by mutableStateOf(0)
    private var loadErr by mutableStateOf("")

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val url = intent.getStringExtra("url") ?: "https://accounts.pixiv.net/login"
        val name = intent.getStringExtra("name") ?: "Pixiv"
        val th = Prefs(this).theme
        Ui.apply(th, ThemeStore.list(this).firstOrNull { it.id == th })
        CookieManager.getInstance().setAcceptCookie(true)
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                val w = web
                if (w != null && w.canGoBack()) w.goBack() else done(name)
            }
        })
        setContent {
            Column(Modifier.fillMaxSize().background(Color(0xFF120A11)).systemBarsPadding()) {
                Row(Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("Connexion à $name", color = Color(0xFFF4ECE4), fontWeight = FontWeight.SemiBold,
                        modifier = Modifier.weight(1f).padding(start = 8.dp))
                    TextButton(onClick = { done(name) }) { Text("Terminé", color = Color(0xFFF07A1E), fontWeight = FontWeight.SemiBold) }
                }
                if (loadPct in 1..99) LinearProgressIndicator(progress = { loadPct / 100f }, modifier = Modifier.fillMaxWidth().height(3.dp),
                    color = Color(0xFFF07A1E), trackColor = Color(0x33FFFFFF))
                if (loadErr.isNotEmpty()) Text(loadErr, color = Color(0xFFFCA5A5), fontSize = 12.5.sp,
                    modifier = Modifier.fillMaxWidth().background(Color(0xFF2A1215)).padding(10.dp))
                Box(Modifier.fillMaxSize().background(Color.White)) {
                    AndroidView(modifier = Modifier.fillMaxSize(), factory = { ctx -> makeWebView(ctx, url) })
                }
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun makeWebView(ctx: android.content.Context, url: String): WebView = WebView(ctx).apply {
        web = this
        setBackgroundColor(android.graphics.Color.WHITE)
        with(settings) {
            javaScriptEnabled = true
            domStorageEnabled = true
            @Suppress("DEPRECATION")
            databaseEnabled = true
            javaScriptCanOpenWindowsAutomatically = true
            loadWithOverviewMode = true
            useWideViewPort = true
            mediaPlaybackRequiresUserGesture = false
            userAgentString = Net.UA // Chrome mobile, sans le marqueur "wv" des navigateurs integres
        }
        // pas d'assombrissement automatique (pages noires) et pas d'en-tete "X-Requested-With"
        // qui signale aux sites qu'on est dans une appli (Instagram/X bloquent alors la page)
        if (WebViewFeature.isFeatureSupported(WebViewFeature.ALGORITHMIC_DARKENING))
            WebSettingsCompat.setAlgorithmicDarkeningAllowed(settings, false)
        if (WebViewFeature.isFeatureSupported(WebViewFeature.REQUESTED_WITH_HEADER_ALLOW_LIST))
            WebSettingsCompat.setRequestedWithHeaderOriginAllowList(settings, emptySet())
        CookieManager.getInstance().setAcceptThirdPartyCookies(this, true)
        webChromeClient = object : WebChromeClient() {
            override fun onProgressChanged(view: WebView?, newProgress: Int) { this@LoginActivity.loadPct = newProgress }
        }
        webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                val s = request.url.scheme ?: return true
                // instagram://, twitter://, intent://… : ces sites veulent ouvrir leur propre appli -> on reste ici
                return s != "http" && s != "https"
            }
            override fun onPageStarted(view: WebView?, u: String?, favicon: Bitmap?) { this@LoginActivity.loadErr = "" }
            override fun onReceivedError(view: WebView?, request: WebResourceRequest?, err: WebResourceError?) {
                if (request?.isForMainFrame == true) this@LoginActivity.loadErr = "Page indisponible : ${err?.description ?: "erreur réseau"} — Retour ou Terminé."
            }
        }
        loadUrl(url)
    }

    private fun done(name: String) {
        CookieManager.getInstance().flush()
        val ok = Engine.connected(name)
        Toast.makeText(this, if (ok) "$name : connecté ✓" else "$name : pas encore connecté", Toast.LENGTH_SHORT).show()
        finish()
    }

    override fun onDestroy() {
        web?.destroy()
        web = null
        super.onDestroy()
    }
}
