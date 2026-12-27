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

    private companion object {
        const val KEY_RINGS = "capacity_rings_layout"
    }
}
