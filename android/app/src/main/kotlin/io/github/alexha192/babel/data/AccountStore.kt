package io.github.alexha192.babel.data

import android.content.Context
import androidx.datastore.core.CorruptionException
import androidx.datastore.core.DataStore
import androidx.datastore.core.DataStoreFactory
import androidx.datastore.core.Serializer
import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import com.google.crypto.tink.Aead
import com.google.crypto.tink.RegistryConfiguration
import com.google.crypto.tink.aead.AeadConfig
import com.google.crypto.tink.aead.PredefinedAeadParameters
import com.google.crypto.tink.integration.android.AndroidKeysetManager
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.first
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import java.io.File
import java.io.InputStream
import java.io.OutputStream
import java.security.GeneralSecurityException

/** The connection to the server. The password is not here and is never stored (A-3). */
@Serializable
data class Account(val origin: String, val token: String, val deviceId: String)

@Serializable
data class Stored(val account: Account? = null)

/** AES-256-GCM with a keyset that only the Android Keystore can unwrap (A-4). */
class AccountStore(context: Context) {

    private val aead: Aead by lazy {
        AeadConfig.register()
        val manager = AndroidKeysetManager.Builder()
            .withSharedPref(context, "account_keyset", "babel_keys")
            .withKeyTemplate(com.google.crypto.tink.KeyTemplate.createFrom(PredefinedAeadParameters.AES256_GCM))
            .withMasterKeyUri("android-keystore://babel_master_key")
            .build()
        // Tink falls back to an unwrapped keyset if the Keystore fails. Refuse that.
        check(manager.isUsingKeystore) { "Android Keystore is not available" }
        manager.keysetHandle.getPrimitive(RegistryConfiguration.get(), Aead::class.java)
    }

    private val store: DataStore<Stored> = DataStoreFactory.create(
        serializer = object : Serializer<Stored> {
            override val defaultValue = Stored()

            override suspend fun readFrom(input: InputStream): Stored = try {
                val plain = aead.decrypt(input.readBytes(), CONTEXT)
                Json.decodeFromString(Stored.serializer(), plain.toString(Charsets.UTF_8))
            } catch (e: GeneralSecurityException) {
                throw CorruptionException("account file cannot be decrypted")
            } catch (e: IllegalArgumentException) {
                throw CorruptionException("account file cannot be read")
            }

            override suspend fun writeTo(t: Stored, output: OutputStream) {
                val plain = Json.encodeToString(Stored.serializer(), t).toByteArray()
                output.write(aead.encrypt(plain, CONTEXT))
            }
        },
        corruptionHandler = ReplaceFileCorruptionHandler { Stored() },
        produceFile = { File(context.filesDir, "account.bin") },
    )

    val account: Flow<Stored> = store.data

    suspend fun current(): Account? = store.data.first().account

    suspend fun save(account: Account) {
        store.updateData { Stored(account) }
    }

    suspend fun clear() {
        store.updateData { Stored() }
    }

    private companion object {
        val CONTEXT = "babel-account-v1".toByteArray()
    }
}
