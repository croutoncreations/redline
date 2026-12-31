package com.croutoncreations.redline

import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeoutOrNull
import org.junit.Assert.*
import org.junit.Test

class PushClientTest {
    @Test fun lateNativeResultCannotPostOrAdvanceAfterCancellation() = runBlocking {
        val started = CompletableDeferred<Unit>()
        val release = CountDownLatch(1)
        val finished = CountDownLatch(1)
        val cursor = PushCursor(10)
        var posted = false
        val wake = async {
            corePushCall {
                started.complete(Unit)
                try {
                    check(release.await(5, TimeUnit.SECONDS))
                    11L
                } finally {
                    finished.countDown()
                }
            }.also {
                posted = true
                cursor.advance(it)
            }
        }
        try {
            withTimeoutOrNull(2_000) { started.await() } ?: error("native fake did not start")
            wake.cancel()
            // Joining must not wait for the blocking native operation.
            assertNotNull(withTimeoutOrNull(1_000) { wake.join(); true })
        } finally {
            release.countDown()
        }
        assertTrue(finished.await(2, TimeUnit.SECONDS))
        assertFalse(posted)
        assertEquals(10L, cursor.lastSeenId)
    }

    @Test fun nativeErrorsReachTheCaller() = runBlocking {
        try {
            corePushCall<Unit> { error("desktop refused") }
            fail("native error was swallowed")
        } catch (error: IllegalStateException) {
            assertEquals("desktop refused", error.message)
        }
    }

    @Test fun cancelledUploadCannotOverwriteRecovery() = runBlocking {
        val started = CompletableDeferred<Unit>()
        val release = CountDownLatch(1)
        val stored = java.util.concurrent.atomic.AtomicReference<String?>(null)
        val first = async {
            registrationCall {
                started.complete(Unit)
                check(release.await(5, TimeUnit.SECONDS))
                stored.set("old")
            }
        }
        val replacement = try {
            assertNotNull(withTimeoutOrNull(2_000) { started.await() })
            first.cancel()
            assertNotNull(withTimeoutOrNull(1_000) { first.join() })
            stored.set(null)
            async(start = CoroutineStart.UNDISPATCHED) {
                registrationCall { assertEquals("old", stored.getAndSet("replacement")) }
            }.also { assertFalse(it.isCompleted) }
        } finally {
            release.countDown()
        }
        assertNotNull(withTimeoutOrNull(2_000) { replacement.await() })
        assertEquals("replacement", stored.get())
    }

    @Test fun optionalProbeFailureKeepsCurrentRegistration() = runBlocking {
        reconcilePushRegistration(
            due = false, missing = { error("offline") },
            pending = { false }, setPending = { fail("unexpected state change") },
            register = { fail("unexpected registration") }, catchUp = { error("unexpected fetch") },
        )
    }

    @Test fun interruptedRotationAndInboxFailureSurviveUntilSuccessfulResume() = runBlocking {
        var pending = false
        var uploads = 0
        var reads = 0
        suspend fun refresh(lost: Boolean, due: Boolean) = reconcilePushRegistration(
            due = due, missing = { lost }, pending = { pending }, setPending = { pending = it },
            register = { rotate ->
                check(pending)
                if (rotate) throw kotlinx.coroutines.CancellationException("interrupted rotation")
                uploads++
            },
            catchUp = { if (++reads == 1) error("inbox offline") else true },
        )
        try {
            refresh(lost = true, due = false)
            fail("cancellation was swallowed")
        } catch (_: kotlinx.coroutines.CancellationException) {
            assertTrue(pending)
        }
        // onNewToken uploads the replacement, but the first inbox read fails.
        refresh(lost = false, due = true)
        assertTrue(pending)
        refresh(lost = false, due = false)
        assertFalse(pending)
        refresh(lost = false, due = false)
        assertEquals(1, uploads)
        assertEquals(2, reads)
    }
}
