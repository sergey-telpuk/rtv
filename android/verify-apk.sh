#!/usr/bin/env bash
# Fails unless the release APK is signed with v1+v2+v3, zipaligned and has a sane manifest.
# Usage: android/verify-apk.sh path/to/app-release.apk
set -euo pipefail

apk="${1:?usage: verify-apk.sh <apk>}"
sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-/opt/android-sdk}}"
tools="$(ls -d "$sdk"/build-tools/* | sort -V | tail -n 1)"
public_cert="5b2f77f047303777246875dc7f0cec542463f10d301a7529f00e4febcb647569"

report="$("$tools/apksigner" verify --verbose --print-certs --min-sdk-version 23 "$apk")"
echo "$report" | grep -E "^(Verifies|Verified using)"
for scheme in "v1 scheme" "v2 scheme" "v3 scheme"; do
  echo "$report" | grep -q "Verified using $scheme.*: true" || { echo "::error::APK is not signed with the $scheme"; exit 1; }
done

# apksigner checks that the v1, v2 and v3 signers are identical, so the v1 certificate is the signer.
cert="$(unzip -p "$apk" 'META-INF/*.RSA' | openssl pkcs7 -inform DER -print_certs | openssl x509 -noout -fingerprint -sha256 | sed 's/.*=//; s/://g' | tr 'A-F' 'a-f')"
echo "Signer certificate SHA-256: $cert"
if [ -z "${RTV_KEYSTORE:-}" ] && [ "$cert" != "$public_cert" ]; then
  echo "::error::APK is not signed with the committed rtv-public.jks"
  exit 1
fi

"$tools/zipalign" -c -P 16 4 "$apk" || { echo "::error::APK is not zipaligned"; exit 1; }
echo "zipalign: OK"

"$tools/aapt2" dump badging "$apk" | grep -E "^(package|sdkVersion|minSdkVersion|targetSdkVersion|native-code)"
