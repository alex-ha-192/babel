# Babel for Android

```sh
./gradlew testDebugUnitTest lintDebug assembleDebug
./gradlew connectedDebugAndroidTest   # needs a device or emulator
```

The debug APK is `app/build/outputs/apk/debug/app-debug.apk`. Release builds are unsigned until
the owner's signing key exists.

## The reader

A book is untrusted. `reader/ChapterCleaner` rebuilds every chapter from an allow-list,
`reader/WebViewGuard` locks each Readium WebView down and serves only the book's own files with a
policy that allows scripts by nonce, and `BabelApp` sends all other WebView traffic nowhere.

## Where this differs from the plan

- The content policy in `docs/plan/android.md` cannot work: Chromium ignores a source that contains
  an underscore, such as `https://readium_assets`. The policy here is stricter: no script by
  address at all, only Readium's own tags by nonce; its files are served from the book's origin.
- `compileSdk` is 37.1, which Compose 1.13 requires.
- Fixed-layout books are shown as ordinary reflowable text.

## Updating dependencies

`gradle/verification-metadata.xml` holds a SHA-256 for every artifact. After changing a version:

```sh
./gradlew --write-verification-metadata sha256 testDebugUnitTest lintDebug assembleRelease assembleDebugAndroidTest
```

Fonts in `app/src/main/assets/fonts` are under the Open Font License; see `assets/licences`.
