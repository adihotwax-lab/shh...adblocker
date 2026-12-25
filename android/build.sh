#!/bin/sh
# Builds the Android app. Needs Go, Java 17 or newer, Gradle 9.5 or newer, and
# the Android SDK with an NDK (ANDROID_HOME and ANDROID_NDK_HOME).
set -e
cd "$(dirname "$0")"
root=$(cd .. && pwd)
PATH=$root/dist/bin:$PATH
mkdir -p app/libs
(cd .. && GOBIN=$root/dist/bin go install tool &&
  gomobile bind -target "${TARGETS:-android/arm64,android/arm,android/amd64}" -androidapi 26 -javapkg shh \
    -trimpath -ldflags '-s -w' -o android/app/libs/core.aar ./mobile)
[ $# -gt 0 ] || set -- assembleDebug assembleRelease
gradle --console plain "$@"
