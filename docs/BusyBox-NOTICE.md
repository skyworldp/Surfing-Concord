# BusyBox for ARM64 Android

The ARM64 module includes BusyBox v1.36.1.1 by topjohnwu and the BusyBox contributors. BusyBox is a separate executable distributed under the GNU General Public License, version 2 only. See [BusyBox-LICENSE.txt](BusyBox-LICENSE.txt) for the license text.

The file in `box_bll/bin/busybox` is the unmodified `arm64-v8a/libbusybox.so` executable from [the distribution used by Magisk](https://github.com/topjohnwu/magisk-files/releases/download/files/busybox-1.36.1.1.zip). Its static Android Bionic build runs on both 4 KiB and 16 KiB kernels. The filename of this upstream entry ends in .so for Android packaging. The installer executes it as a command.

- The [Magisk v31.1 build script](https://github.com/topjohnwu/Magisk/blob/0972f67d97f9b6302b67c5171283330c74114b4a/app/build-logic/src/main/java/Setup.kt#L103-L106) specifies the archive and its digest.
- Archive SHA-256 is `b4d0551feabaf314e53c79316c980e8f66432e9fb91a69dbbf10a93564b40951`.
- ARM64 executable SHA-256 is `4d60ab3f5a59ebb2ca863f2f514e6924401b581e9b64f602665c008177626651`.
- The maintainer publishes the [Android NDK BusyBox source tree](https://github.com/topjohnwu/ndk-busybox/tree/android-ndk-1.36.1) and the [license](https://github.com/topjohnwu/ndk-busybox/blob/1c0ca97aafb9698ab7770ce1f67af1a84b469cdb/LICENSE). The upstream project is [BusyBox](https://busybox.net/).

The x86_64 WSA test package uses the installed root manager's BusyBox.
