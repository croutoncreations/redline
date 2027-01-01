package com.croutoncreations.redline

import android.content.Context
import android.content.SharedPreferences
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey

/** Real pairings use encrypted settings. Hosted demos supply an in-memory configuration. */
interface ClientCredentials {
    val baseUrl: String
    val token: String
    val relayUrl: String
    val desktopKey: String
    val relaySession: String
    val relayConfigured: Boolean
        get() = relayConfigurationComplete(relayUrl, desktopKey, relaySession)

    /** Whether to ask for every desktop account; see [DisplayPreferences.fullView]. */
    val fullView: Boolean get() = false
}

data class PairingConfiguration(
    override val baseUrl: String,
    override val token: String,
    override val relayUrl: String,
    override val desktopKey: String,
    override val relaySession: String,
) : ClientCredentials {
    override fun toString() = "PairingConfiguration([redacted])"
}

interface PairingStore {
    /** Stores credential and every route as one transaction. */
    fun updatePairing(configuration: PairingConfiguration)

    /**
     * Forgets everything about the paired desktop.
     *
     * Part of the interface so unpairing can be tested without a device. The
     * risk being guarded against is a partial clear, which leaves a phone that
     * looks unpaired but is still carrying one desktop's relay details.
     */
    fun clear()

}

/**
 * Where the app finds the Redline service, and the credential it uses.
 *
 * The credential is a bearer token with full API access, so it is held in
 * [EncryptedSharedPreferences], keyed from the Android Keystore. The Keystore
 * key is hardware-backed where the device offers it and never leaves the
 * secure element, so the stored file is useless on its own — which matters
 * because a plain preferences file is readable on a rooted or backed-up device.
 *
 * If encrypted storage cannot open, credential storage fails closed. A bearer
 * token with full API access must never silently move to plaintext because of
 * a transient Keystore fault.
 */
class RedlineSettings(private val context: Context) : PairingStore, ClientCredentials {

    private val preferences: SharedPreferences = try {
        val key = MasterKey.Builder(context)
            .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
            .build()
        EncryptedSharedPreferences.create(
            context,
            ENCRYPTED_FILE,
            key,
            EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
            EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
        ).also {
            // Versions before secure storage became fail-closed could leave a
            // bearer token in this file after a transient Keystore failure.
            clearLegacyPlaintext(context)
        }
    } catch (error: Exception) {
        clearLegacyPlaintext(context)
        throw IllegalStateException("secure credential storage is unavailable", error)
    }

    private val display = DisplayPreferences(context)
    override val fullView: Boolean get() = display.fullView

    /** Credential storage is always Keystore-backed or construction fails. */
    val usingEncryptedStorage: Boolean get() = true

    override val baseUrl: String
        get() = resolvedBaseUrl(
            hasStoredValue = preferences.contains(KEY_BASE_URL),
            storedValue = preferences.getString(KEY_BASE_URL, null),
        )

    override val token: String
        get() = preferences.getString(KEY_TOKEN, null) ?: ""

    /** Where to reach the relay, or "" when this desktop published none. */
    override val relayUrl: String
        get() = preferences.getString(KEY_RELAY_URL, null) ?: ""

    /**
     * The desktop's Noise static public key.
     *
     * Without it there is nothing to authenticate the far end of a relayed
     * session against, so a relay connection must not be attempted.
     */
    override val desktopKey: String
        get() = preferences.getString(KEY_DESKTOP_KEY, null) ?: ""

    /** This desktop's session on the relay, or "" when it published none. */
    override val relaySession: String
        get() = preferences.getString(KEY_RELAY_SESSION, null) ?: ""

    fun updateRelay(
        relayUrl: String,
        desktopKey: String,
        relaySession: String,
    ) {
        preferences.edit()
            .putString(KEY_RELAY_URL, relayUrl)
            .putString(KEY_DESKTOP_KEY, desktopKey)
            .putString(KEY_RELAY_SESSION, relaySession)
            .apply()
    }

    /** Whether this device has been paired with a Redline desktop. */
    val isPaired: Boolean get() = token.isNotBlank()

    fun update(baseUrl: String, token: String) {
        preferences.edit()
            .putString(KEY_BASE_URL, baseUrl)
            .putString(KEY_TOKEN, token)
            .apply()
    }

    override fun updatePairing(configuration: PairingConfiguration) {
        preferences.edit()
            .putString(KEY_BASE_URL, configuration.baseUrl)
            .putString(KEY_TOKEN, configuration.token)
            .putString(KEY_RELAY_URL, configuration.relayUrl)
            .putString(KEY_DESKTOP_KEY, configuration.desktopKey)
            .putString(KEY_RELAY_SESSION, configuration.relaySession)
            // The phone never holds an entitlement token (docs/relay-entitlement.md):
            // admission is host-gated, not token-gated. Any value from a QR
            // scanned before this change is discarded, not carried forward,
            // and any value stored by an older install is removed below.
            .remove(KEY_ENTITLEMENT)
            .apply()
    }

    /**
     * Forgets the credential.
     *
     * Used when the desktop rejects it: keeping a credential the service has
     * already refused only produces the same failure on every launch, and
     * clearing it returns the app to the pairing screen where the fix is.
     */
    override fun clear() {
        preferences.edit()
            .remove(KEY_TOKEN)
            .remove(KEY_BASE_URL)
            .remove(KEY_RELAY_URL)
            .remove(KEY_DESKTOP_KEY)
            .remove(KEY_RELAY_SESSION)
            // Removed even though nothing writes it anymore, so an entitlement
            // token stored by an older install does not survive unpairing.
            .remove(KEY_ENTITLEMENT)
            .apply()
        // Also remove credentials written by pre-fail-closed versions.
        clearLegacyPlaintext(context)
    }

    private companion object {
        const val KEY_BASE_URL = "base_url"
        const val KEY_TOKEN = "token"
        const val KEY_RELAY_URL = "relay_url"
        const val KEY_DESKTOP_KEY = "desktop_key"
        const val KEY_RELAY_SESSION = "relay_session"
        // No longer written; kept only as the key to remove on every write and
        // every clear(), so an entitlement token stored by an older install
        // (before the phone stopped holding one) cannot linger indefinitely.
        const val KEY_ENTITLEMENT = "entitlement_token"

        const val ENCRYPTED_FILE = "redline.secure"
        const val PLAIN_FILE = "redline"

        fun clearLegacyPlaintext(context: Context) {
            val legacy = context.getSharedPreferences(PLAIN_FILE, Context.MODE_PRIVATE)
            // commit(), not apply(): construction must not continue while a
            // full-access bearer token may still be queued for deletion.
            if (!legacy.edit().clear().commit() || legacy.all.isNotEmpty()) {
                throw IllegalStateException("legacy plaintext credentials could not be removed")
            }
            // An empty file is harmless; delete it when the platform can.
            context.deleteSharedPreferences(PLAIN_FILE)
        }
    }
}

// Pairing supplies the real address. Localhost is only the unconfigured debug
// default; an explicitly stored empty string means relay-only and stays empty.
internal fun resolvedBaseUrl(hasStoredValue: Boolean, storedValue: String?): String =
    if (hasStoredValue) storedValue.orEmpty() else "http://127.0.0.1:7436"

internal fun relayConfigurationComplete(relayUrl: String, desktopKey: String, relaySession: String): Boolean =
    relayUrl.isNotBlank() && desktopKey.isNotBlank() && relaySession.isNotBlank()
