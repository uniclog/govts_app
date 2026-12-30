# Android

- Keep SDK callbacks thread-safe. Run blocking calls off the UI thread. Notify the SDK about network changes. [Voice repository](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/voice/VoiceRepository.kt)
- Preserve identity when migrating an existing seed into Android Keystore protection. [Key storage](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/voice/KeystoreSeed.kt)
- Feed 960 mono PCM samples per frame. Stop capture before releasing a pending read. Keep foreground listening available without microphone permission. [Device](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/voice/AndroidAudioDevice.kt)
- Start projection only after consent and foreground service readiness. Release capture on stop. [Service](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/voice/VoiceService.kt) · [Screen](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/screen/ScreenRepository.kt)
- Keep UI preferences local. Stage content URIs through the SDK queue. [Settings](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/data/AppSettings.kt) · [Files](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/files/FileRepository.kt)
