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

    private companion object {
        const val KEY_FULL_VIEW = "full_view"
        const val KEY_RINGS = "capacity_rings_layout"
    }
}
