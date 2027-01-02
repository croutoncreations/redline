package com.croutoncreations.redline

import android.content.Context

/**
 * Look-and-feel choices that hold no secrets, so plain preferences are right
 * (the credential store is encrypted; this does not need to be).
 */
class DisplayPreferences(context: Context) {
    private val prefs = context.getSharedPreferences("redline.display", Context.MODE_PRIVATE)

    /** The ring-tile capacity layout (on by default) or the classic one. */
    var ringsLayout: Boolean
        get() = prefs.getBoolean(KEY_RINGS, true)
        set(value) { prefs.edit().putBoolean(KEY_RINGS, value).apply() }

    /**
     * Show every desktop account instead of the limited Android view. Only
     * builds made with REDLINE_ANDROID_FULL_VIEW=true offer it, on by default;
     * in any other build a saved choice has no effect.
     */
    var fullView: Boolean
        get() = BuildConfig.FULL_VIEW && prefs.getBoolean(KEY_FULL_VIEW, true)
        set(value) { prefs.edit().putBoolean(KEY_FULL_VIEW, value).apply() }

    /** Reset notices closed on Usage. A changed deadline is a new notice. */
    var dismissedResets: Set<String>
        get() = prefs.getStringSet(KEY_RESETS, emptySet()).orEmpty().toSet()
        set(value) { prefs.edit().putStringSet(KEY_RESETS, value).apply() }

    private companion object {
        const val KEY_RESETS = "dismissed_resets"
        const val KEY_FULL_VIEW = "full_view"
        const val KEY_RINGS = "capacity_rings_layout"
    }
}
