#!/usr/bin/env bash
# Inspects a built APK: A-6, A-12, A-13. Usage: check-apk.sh app.apk
set -euo pipefail
apk=$1
aapt2=$(ls -d "$ANDROID_HOME"/build-tools/*/ | sort -V | tail -1)aapt2
tree=$("$aapt2" dump xmltree --file AndroidManifest.xml "$apk")

fail() { echo "check-apk: $*" >&2; exit 1; }

if grep -qE 'android:(debuggable|testOnly)\([^)]*\)=true' <<<"$tree"; then
    fail "the APK is debuggable or test-only"
fi

permissions=$("$aapt2" dump permissions "$apk" | sed -n "s/^uses-permission: name='\([^']*\)'.*/\1/p" | sort)
allowed=$(sort <<'LIST'
android.permission.ACCESS_NETWORK_STATE
android.permission.FOREGROUND_SERVICE
android.permission.INTERNET
android.permission.RECEIVE_BOOT_COMPLETED
android.permission.WAKE_LOCK
io.github.alexha192.babel.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION
LIST
)
extra=$(comm -23 <(echo "$permissions") <(echo "$allowed"))
[ -z "$extra" ] || fail "unexpected permissions: $extra"

# Names of the components that other apps can reach.
exported=$(awk '
    /E: / { if (on) print name; on = 0; name = ""; kind = $2 }
    /android:name\(/ && kind ~ /^(activity|activity-alias|service|receiver|provider)$/ && name == "" {
        split($0, parts, "\""); name = parts[2] }
    /android:exported\([^)]*\)=true/ { on = 1 }
    END { if (on) print name }
' <<<"$tree" | sort)
expected=$(sort <<'LIST'
androidx.work.impl.background.systemjob.SystemJobService
io.github.alexha192.babel.ui.MainActivity
LIST
)
[ "$exported" = "$expected" ] || fail "exported components: $exported"

if unzip -l "$apk" | grep -qiE 'firebase|crashlytics|play-services|google-services'; then
    fail "analytics or Play Services files found"
fi
echo "check-apk: ok"
