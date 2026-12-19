# gomobile: the native library calls the Java bindings and the app's
# AudioDevice / KeyStore / Listener implementations through JNI by name.
-keep class go.** { *; }
-keep class io.uniclog.sonoryx.** { *; }
-keep class * implements io.uniclog.sonoryx.AudioDevice { *; }
-keep class * implements io.uniclog.sonoryx.KeyStore { *; }
-keep class * implements io.uniclog.sonoryx.Listener { *; }

# libwebrtc calls its Java classes from native code by name.
-keep class org.webrtc.** { *; }
-dontwarn org.webrtc.**
