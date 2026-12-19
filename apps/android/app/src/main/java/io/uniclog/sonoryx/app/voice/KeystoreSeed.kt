package io.uniclog.sonoryx.app.voice

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import android.util.Log
import io.uniclog.sonoryx.KeyStore
import java.io.File
import java.security.KeyStore as JavaKeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * The client's Ed25519 seed, wrapped by an AES-GCM key of the Android
 * Keystore. The wrapping key never leaves the secure hardware (where the
 * phone has one), so a copy of filesDir alone does not carry the identity.
 *
 * A seed from an older build (filesDir/client.seed in plain base64) is taken
 * over on first load and the plain file deleted, so the user keeps their
 * account on the servers.
 */
class KeystoreSeed(private val dir: File) : KeyStore {
    private val wrapped = File(dir, "client.seed.enc")
    private val legacy = File(dir, "client.seed")

    override fun loadSeed(): ByteArray? {
        if (wrapped.exists()) return unwrap(wrapped.readText().trim())
        if (legacy.exists()) {
            val seed = runCatching { Base64.decode(legacy.readText().trim(), Base64.DEFAULT) }.getOrNull()
            if (seed != null && seed.size == SEED_SIZE) {
                saveSeed(seed)
                if (wrapped.exists()) legacy.delete()
                return seed
            }
        }
        return null
    }

    override fun saveSeed(seed: ByteArray) {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val data = cipher.iv + cipher.doFinal(seed)
        val tmp = File(dir, "client.seed.enc.tmp")
        tmp.writeText(Base64.encodeToString(data, Base64.NO_WRAP))
        if (!tmp.renameTo(wrapped)) {
            tmp.delete()
            error("cannot save the client key")
        }
    }

    private fun unwrap(text: String): ByteArray {
        val data = Base64.decode(text, Base64.NO_WRAP)
        require(data.size > IV_SIZE) { "damaged client key" }
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(TAG_BITS, data, 0, IV_SIZE))
        return cipher.doFinal(data, IV_SIZE, data.size - IV_SIZE)
    }

    private fun key(): SecretKey {
        val store = JavaKeyStore.getInstance(PROVIDER).apply { load(null) }
        (store.getEntry(ALIAS, null) as? JavaKeyStore.SecretKeyEntry)?.let { return it.secretKey }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, PROVIDER)
        generator.init(
            KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
        )
        Log.i(TAG, "created the client key wrapper")
        return generator.generateKey()
    }

    private companion object {
        const val TAG = "KeystoreSeed"
        const val PROVIDER = "AndroidKeyStore"
        const val ALIAS = "sonoryx-client-seed"
        const val TRANSFORMATION = "AES/GCM/NoPadding"
        const val IV_SIZE = 12
        const val TAG_BITS = 128
        const val SEED_SIZE = 32
    }
}
