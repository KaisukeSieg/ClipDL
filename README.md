# KasumiDL (ex-ClipDL)

Télécharge vidéos, GIF et musiques depuis X, Instagram, TikTok, Pixiv, YouTube… en un geste.
Appli PC (Windows), extension Chrome/Edge et appli Android.

## Télécharger

Va sur la page **[Releases](../../releases)** :

- **Windows** : `ClipDL-Setup.exe` (ou le `.zip`) → lance-le, il s'installe pour ton compte, sans droits admin.
- **Android** : `ClipDL-Android.apk` → ouvre-le sur le téléphone (autorise l'installation depuis cette source la première fois).

Ensuite, les deux applis se mettent à jour toutes seules : elles vérifient cette page et proposent « Mettre à jour ».

## Ce que ça fait

- Copie un lien (PC) ou « Partager → ClipDL » (Android) : le téléchargement démarre tout seul.
- Formats Auto, MP4, MKV, GIF, MP3. Les GIF de X et les ugoira de Pixiv deviennent de vrais `.gif`.
- Rangement automatique par type : `Images/ClipDL/GIF`, `Vidéos/ClipDL/MP4`, `Musique/ClipDL/MP3`…
- Connexion Pixiv (R-18 / abonnements), Instagram et X pour les contenus qui demandent d'être connecté.
- **PC (KasumiDL 5)** : interface façon Prism (barre latérale avec catégories et sources, liste en tableau ou en vignettes, panneau de détails avec carte du fichier, connexions et courbe de vitesse, page Statistiques), moteur accéléré pour tous les fichiers (jusqu'à 32 connexions, reprise après coupure ou plantage), capture des téléchargements du navigateur par l'extension, file de nuit avec plage horaire et extinction à la fin, ajout en lot (`image[001-120].jpg`).
- **Modèles IA** : liens Hugging Face et Civitai rangés directement dans ComfyUI (checkpoints, loras, vae…) ou LM Studio, avec choix intelligent des fichiers et vérification SHA-256.
- Basé sur [yt-dlp](https://github.com/yt-dlp/yt-dlp) et ffmpeg. Moteur de téléchargement inspiré de [Prism Download Manager](https://github.com/FortoGraphy/prism-download-manager) (MIT), réécrit en Go.

## Code

- `windows/` : appli PC en Go (une seule `.exe`), installateur, extension navigateur (`windows/extension`).
- `android/` : appli Android en Kotlin ([youtubedl-android](https://github.com/yausername/youtubedl-android)).
- GitHub Actions compile tout à chaque modification et publie les versions (`windows-vX.Y.Z`, `android-vX.Y.Z`).
  Pour publier une nouvelle version, augmente `appVersion` (`windows/main.go`) ou `versionName` (`android/app/build.gradle.kts`).
- La clé de signature Android est dans le secret `ANDROID_KEYSTORE_B64` (jamais dans le dépôt).

Usage personnel : respecte les droits des créateurs et les conditions des sites.
