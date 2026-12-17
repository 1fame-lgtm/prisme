# Prisme

Une appli Windows pour tes jeux : couleurs de l'écran, résolution étirée, viseur, HUD, manette et optimiseur, au même endroit. **Aucun droit administrateur demandé.**

## Installer

1. Va dans [Releases](https://github.com/1fame-lgtm/prisme/releases/latest) et télécharge `Prisme-Setup.exe`.
2. Lance-le : Prisme s'installe pour ton compte Windows (pas besoin d'être admin) et met un raccourci sur le Bureau.

Les mises à jour arrivent ensuite toutes seules (Réglages → Mises à jour).

> Lance toujours Prisme par l'installeur ou son raccourci : l'exe seul, copié ailleurs, ne démarre pas (il lui manque les fichiers de son dossier).

## Ce que fait Prisme

| Page | En bref |
|---|---|
| **Couleurs** | Vibrance, teinte, gamma, saturation, par écran, avec des préréglages. Les couleurs d'origine reviennent à la fermeture. |
| **Résolution** | Résolution étirée (ex. 1440 × 1080) temporaire, rien n'est enregistré dans Windows. Confirmation de 15 s. |
| **Viseur** | 15 formes par-dessus le jeu, code de partage. |
| **HUD** | Performances (CPU, GPU, RAM, ping), musique en cours avec paroles, touches clavier / manette. |
| **Jeux** | Jeux Steam, Epic, Riot et Roblox trouvés tout seuls ; réglages par jeu (étirement, couleurs, boost). |
| **Manette** | Manette en 3D qui s'allume en direct. Coupe une touche ou une palette (manette virtuelle ViGEmBus), test des touches fantômes, testeur de flips. |
| **Game Boost** | Ferme les applis de fond pendant que tu joues, puis les rouvre. |
| **Optimiseur** | Indice sur 100 et « Tout optimiser » : réglages Windows (chacun s'annule), nettoyage, RAM Boost protégé en jeu, bouclier de démarrage, latence moteur des jeux Unreal, bilan de la semaine. |
| **Thème** | Thèmes et fonds animés. |

### Couper une touche de la manette

- Il faut le pilote gratuit [ViGEmBus](https://github.com/nefarius/ViGEmBus/releases) (celui de DS4Windows).
- Allume le filtre **avant** de lancer le jeu, Steam fermé. Pour garder Steam ouvert, installe [HidHide](https://github.com/nefarius/HidHide/releases).
- Manettes prises en charge : DualShock 4, DualSense, DualSense Edge, et des manettes Nacon en mode PS4. Une manette Xbox se règle dans l'appli Accessoires Xbox.
- Pas de vibrations tant que le filtre est allumé.

## Depuis le code

Il faut Node.js 22 ou plus récent.

```powershell
npm install
npm start
```

| Commande | Rôle |
|---|---|
| `npm test` | Tests en lecture seule (ne change rien au PC) |
| `npm run smoke` | Lance l'appli cachée, ouvre chaque page, puis quitte |
| `npm run shots` | Captures de toutes les pages sans fenêtre (Python + Playwright) |
| `npm run vendor` | Regénère `src/vendor/three.js` |
| `npm run dist` | Construit `dist/Prisme-Setup.exe` |

## Sous le capot

- Electron, et les API Windows appelées par [koffi](https://koffi.dev) (rien à compiler).
- 3D : [three.js](https://threejs.org) (MIT), empaqueté dans `src/vendor/three.js`.
- Manette virtuelle : protocole du pilote [ViGEmBus](https://github.com/nefarius/ViGEmBus) (Nefarius, BSD-3), parlé directement sans DLL.

## Licence

[MIT](LICENSE)
