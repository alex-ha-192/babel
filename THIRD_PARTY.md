# Fonts, icons and libraries

Babel's own code is under the [licence in this repository](LICENSE). These files in the repository come from others:

| What | Licence | Where |
|---|---|---|
| Young Serif | SIL Open Font License 1.1 | Web page, Android, KOReader plugin |
| Work Sans | SIL Open Font License 1.1 | Web page, Android |
| Literata, Source Serif 4, Merriweather, Bitter, Atkinson Hyperlegible | SIL Open Font License 1.1 | Android |
| Material Symbols, by Google | Apache License 2.0 | Android, KOReader plugin |
| Gradle wrapper | Apache License 2.0 | `android/gradle/wrapper`, `android/gradlew` |

The font licences are beside the fonts, in `server/internal/web/static`, `android/app/src/main/assets/licences` and `koreader/babel.koplugin/fonts`.

Libraries are downloaded when Babel is built. They are listed in `server/go.mod`, `server/e2e/package.json` and `android/gradle/libs.versions.toml`, and each has its own licence.

Babel is not affiliated with Kobo, KOReader, Readium, Tailscale, Open Library or Google.
