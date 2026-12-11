package com.croutoncreations.redline

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

private fun item(
    id: String, run: String, severity: String = "medium", read: Boolean = false, state: String = "proposed",
    edited: Boolean = false, prompt: String? = null, queuedOn: String = "",
) =
    """{"id":"$id","run_id":"$run","task_name":"Task $run","title":"Title $id","severity":"$severity",
        "finding":{"summary":"found $id","evidence":["e1"],"impact":"i"},
        "proposed_prompt":"proposed $id","prompt":"${prompt ?: if (edited) "edited $id" else "proposed $id"}","edited":$edited,
        "state":"$state","read":$read,"seen_count":1,"queued_profile_id":"$queuedOn","extra_field":true}"""

class InboxModelsTest {
    @Test fun decodesTheDesktopsListAndIgnoresUnknownFields() {
        val list = redlineJson.decodeFromString(
            FollowupList.serializer(),
            """{"items":[${item("a", "r1", "high")}],"summary":{"open":1,"unread":1,"unread_high":1,"snoozed":2,"by_severity":{"high":1}}}""",
        )
        val first = list.items.single()
        assertEquals("high", first.severity)
        assertEquals(listOf("e1"), first.finding.evidence)
        assertTrue(first.isOpen)
        assertEquals(1, list.summary.unread)
        assertEquals(2, list.summary.snoozed)
    }

    @Test fun groupsByRunInTheDesktopsOrder() {
        val items = listOf("a" to "r2", "b" to "r1", "c" to "r2", "d" to "r3").map { (id, run) ->
            Followup(id = id, runId = run, taskName = "Task $run")
        }
        val groups = groupFollowupsByRun(items)
        assertEquals(listOf("r2", "r1", "r3"), groups.map { it.runId })
        assertEquals(listOf("a", "c"), groups.first().items.map { it.id })
        assertEquals("Task r2", groups.first().taskName)
        assertEquals("r9", groupFollowupsByRun(listOf(Followup(id = "x", runId = "r9"))).single().taskName)
    }

    @Test fun targetsDescribeEachAccount() {
        val targets = redlineJson.decodeFromString(
            FollowupTargets.serializer(),
            """{"default_profile_id":"p1","default_target":"any","targets":[
              {"profile_id":"p1","account_id":"steve","account_label":"Steve","harness_type":"claude","weekly_remaining":0.94,"known":true,"available":true,"source":true},
              {"profile_id":"p2","account_id":"katie","harness_type":"claude","weekly_remaining":0,"known":false,"available":false,"reason":"paused"}]}""",
        )
        assertEquals("Steve", targets.defaultLabel)
        assertEquals("94% left", targets.targets[0].detail)
        assertEquals("katie", targets.labelFor("p2"))
        assertEquals("paused", targets.targets[1].detail)
        assertEquals("p3", targets.labelFor("p3"))
        assertEquals("Any account with surplus", targets.defaultRowTitle)
        assertEquals("Chooses an eligible compatible account at dispatch", targets.defaultRowDetail)
    }

    @Test fun settingsReadRequireReviewAndToleratesOtherFields() {
        val settings = redlineJson.decodeFromString(
            FollowupSettings.serializer(),
            """{"default_target":"any","ttl_days":14,"push":"high","require_review":true,"task_ttl_days":{"t":7}}""",
        )
        assertTrue(settings.requireReview)
        assertFalse(redlineJson.decodeFromString(FollowupSettings.serializer(), "{}").requireReview)
    }

    @Test fun aNotificationQueueNamesOnlyPinnedAccounts() {
        val targets = FollowupTargets(
            defaultProfileId = "p1",
            targets = listOf(FollowupTarget(profileId = "p1", accountLabel = "steve")),
        )
        assertEquals("Queued on steve", followupQueuedText(FollowupQueuedTask(executionProfileId = "p1"), targets))
        assertEquals("Queued", followupQueuedText(FollowupQueuedTask(executionProfileId = "p9"), targets))
        assertEquals("Queued", followupQueuedText(FollowupQueuedTask(executionProfileId = "p1"), null))
        assertEquals("Queued", followupQueuedText(FollowupQueuedTask(), targets))
        val flexible = redlineJson.decodeFromString(FollowupQueuedTask.serializer(),
            """{"execution_profile_id":"p1","fallback_execution_profile_ids":["p2"]}""")
        assertEquals("Queued · any of 2 profiles", followupQueuedText(flexible, targets))
    }
}

@OptIn(ExperimentalCoroutinesApi::class)
class InboxViewModelTest {
    private val dispatcher = StandardTestDispatcher()

    @Before fun setUp() = Dispatchers.setMain(dispatcher)
    @After fun tearDown() = Dispatchers.resetMain()

    private class Source : InboxSource {
        var items = mutableListOf(item("a", "r1", "high"), item("b", "r2"), item("c", "r1", read = true))
        var unread = 2
        val calls = mutableListOf<String>()
        var refuse: String? = null
        var requireReview = false
        var flexibleQueue = false

        private fun list() = """{"items":[${items.joinToString(",")}],"summary":{"open":${items.size},"unread":$unread}}"""
        private fun answer(call: String, body: () -> String): String {
            calls += call
            refuse?.let { throw IllegalStateException(it) }
            return body()
        }

        override fun listFollowupsJson(states: String) = answer("list $states") { list() }
        override fun followupSummaryJson() = answer("summary") { """{"open":3,"unread":$unread}""" }
        override fun markAllFollowupsReadJson() = answer("read all") { unread = 0; """{"open":3,"unread":0}""" }
        override fun markFollowupReadJson(id: String) = answer("read $id") { unread -= 1; """{"open":3,"unread":$unread}""" }
        override fun followupTargetsJson(id: String) = answer("targets $id") {
            """{"default_profile_id":"p1","targets":[{"profile_id":"p1","account_label":"steve","available":true},{"profile_id":"p2","account_label":"katie","available":true}]}"""
        }
        override fun followupSettingsJson() = answer("settings") { """{"require_review":$requireReview,"push":"high"}""" }
        override fun queueFollowupJson(id: String, profileId: String, prompt: String, note: String, reviewed: Boolean) =
            answer("queue $id|$profileId|$prompt|$note|$reviewed") {
                items.removeAll { it.contains("\"id\":\"$id\"") }
                """{"followup":${item(id, "r1", state = "queued")},"task":{"id":"followup-1","execution_profile_id":"${profileId.ifBlank { "p1" }}","fallback_execution_profile_ids":${if (flexibleQueue) "[\"p2\"]" else "[]"}}}"""
            }
        override fun dismissFollowupJson(id: String) = answer("dismiss $id") { item(id, "r1", state = "dismissed") }
        override fun snoozeFollowupJson(id: String, duration: String) = answer("snooze $id $duration") { item(id, "r1", state = "snoozed") }
        override fun saveFollowupPromptJson(id: String, prompt: String) = answer("save $id $prompt") { item(id, "r1", edited = true, prompt = prompt) }
        override fun resetFollowupPromptJson(id: String) = answer("reset $id") { item(id, "r1") }
        override fun undoFollowupJson(id: String) = answer("undo $id") { item(id, "r1") }
        override fun restoreFollowupJson(id: String) = answer("restore $id") {
            items.removeAll { it.contains("\"id\":\"$id\"") }
            item(id, "r1")
        }
        override fun isUnauthorized(error: Throwable) = false
        override fun errorMessage(error: Throwable) = error.message ?: "?"
    }

    @Test fun loadsOpenItemsGroupedByRunWithTheUnreadBadge() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(listOf("list proposed"), source.calls.filter { it.startsWith("list") })
        assertEquals(listOf("r1", "r2"), model.state.value.groups.map { it.runId })
        assertEquals(2, model.state.value.badge)

        model.selectFilter(InboxFilter.DONE); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("list queued,dismissed,expired", source.calls.last())
    }

    @Test fun markAllReadClearsTheBadgeButKeepsTheItems() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.markAllRead(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(0, model.state.value.badge)
        assertEquals(3, model.state.value.list?.items?.size)
        assertTrue("read all" in source.calls)
    }

    @Test fun aReviewRequiredRefusalOpensTheReviewInsteadOfAnError() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        // The setting was switched on elsewhere after this phone last loaded it.
        source.refuse = "review required: open the follow-up and queue it from its review"
        model.queue("a"); dispatcher.scheduler.advanceUntilIdle()
        source.refuse = null
        assertEquals("a", model.state.value.review?.id)
        assertTrue(model.state.value.requireReview)
    }

    @Test fun aDraftThatCantBeSavedOnCloseIsKept() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
        source.refuse = "desktop unreachable"
        model.editPrompt("My edit")
        model.closeReview(); dispatcher.scheduler.advanceUntilIdle()
        source.refuse = null
        assertEquals("My edit", model.state.value.review?.draft)
        assertTrue(model.state.value.message!!.text.startsWith("Couldn't save draft"))
    }

    @Test fun markingOneItemReadLowersTheBadgeAndKeepsItOpen() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.markRead("a"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("read a" in source.calls)
        assertEquals(1, model.state.value.knownUnread)
        assertTrue(model.state.value.list!!.items.first { it.id == "a" }.read)
    }

    @Test fun queueOnTheDefaultOffersUndo() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.queue("a"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("queue a||||false" in source.calls)
        assertEquals(InboxMessage("Queued on steve", undoId = "a"), model.state.value.message)
        assertFalse(model.state.value.list!!.items.any { it.id == "a" })

        model.undo("a"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("undo a" in source.calls)
        assertEquals("Back in the inbox", model.state.value.message?.text)
    }

    @Test fun pickingAnAccountQueuesThereAndNamesIt() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openAccounts("b"); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("b", model.state.value.sheetFor)
        assertEquals("steve", model.state.value.targets["b"]?.defaultLabel)
        model.queue("b", profileId = "p2"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("queue b|p2|||false" in source.calls)
        assertEquals("Queued on katie", model.state.value.message?.text)
        assertNull(model.state.value.sheetFor)
    }

    @Test fun snoozeAndDismissRemoveTheItemAndARefusalIsASnackbar() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        source.items.removeAt(1)
        model.snooze("b", "3d"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("snooze b 3d" in source.calls)
        assertEquals("Snoozed for 3 days", model.state.value.message?.text)
        assertFalse(model.state.value.list!!.items.any { it.id == "b" })

        source.refuse = "follow-up is queued"
        model.dismiss("a"); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("follow-up is queued", model.state.value.message?.text)
        assertNull(model.state.value.failure)
        assertTrue(model.state.value.list!!.items.any { it.id == "a" })
        assertTrue(model.state.value.working.isEmpty())
    }

    @Test fun reviewEditsSavesResetsAndQueuesTheEditedPromptWithANote() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("proposed a", model.state.value.review?.draft)
        assertFalse(model.state.value.reviewEdited)

        model.selectReviewTab(ReviewTab.PROMPT)
        model.editPrompt("mine")
        assertTrue(model.state.value.reviewEdited)
        model.savePrompt(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("save a mine" in source.calls)

        model.resetPrompt(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("proposed a", model.state.value.review?.draft)

        model.editPrompt("final")
        model.editNote(" check SES ")
        model.chooseReviewAccount("p2")
        model.queueReviewed(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("queue a|p2|final|check SES|true" in source.calls)
        assertNull(model.state.value.review)
    }

    @Test fun anUnchangedReviewQueuesTheSavedPrompt() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("b"); dispatcher.scheduler.advanceUntilIdle()
        model.queueReviewed(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("queue b||||true" in source.calls)
    }

    @Test fun summaryRefreshUpdatesTheBadgeOnly() = runTest(dispatcher) {
        val source = Source()
        source.unread = 5
        val model = InboxViewModel(source, dispatcher)
        model.refreshSummary(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(5, model.state.value.badge)
        assertNull(model.state.value.list)
    }

    @Test fun requireReviewTurnsOneTapQueueIntoReview() = runTest(dispatcher) {
        val source = Source()
        source.requireReview = true
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue(model.state.value.requireReview)

        model.queue("a"); dispatcher.scheduler.advanceUntilIdle()
        assertFalse(source.calls.any { it.startsWith("queue") })
        assertEquals("a", model.state.value.review?.id)
        model.closeReview()

        // The account sheet's choice carries into the review.
        model.openAccounts("b"); dispatcher.scheduler.advanceUntilIdle()
        model.queue("b", profileId = "p2"); dispatcher.scheduler.advanceUntilIdle()
        assertFalse(source.calls.any { it.startsWith("queue") })
        assertNull(model.state.value.sheetFor)
        assertEquals(InboxReview(id = "b", draft = "proposed b", profileId = "p2"), model.state.value.review)
        model.queueReviewed(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("queue b|p2|||true" in source.calls)
    }

    @Test fun anOlderDesktopWithoutSettingsKeepsOneTapQueue() = runTest(dispatcher) {
        val source = object : InboxSource by Source() {
            override fun followupSettingsJson(): String = throw IllegalStateException("not found")
        }
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        assertFalse(model.state.value.requireReview)
        assertNull(model.state.value.failure)
        assertNull(model.state.value.message)
    }

    @Test fun closingTheReviewSavesAChangedDraft() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
        model.editPrompt("mine")
        model.closeReview(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("save a mine" in source.calls)
        assertEquals(1, source.calls.count { it.startsWith("save") })
        assertNull(model.state.value.review)
        assertEquals("Draft saved", model.state.value.message?.text)

        // Nothing changed: nothing saved, nothing said.
        model.dismissMessage()
        source.calls.clear()
        model.openReview("b"); dispatcher.scheduler.advanceUntilIdle()
        model.closeReview(); dispatcher.scheduler.advanceUntilIdle()
        assertFalse(source.calls.any { it.startsWith("save") || it.startsWith("reset") })
        assertNull(model.state.value.message)
    }

    @Test fun closingAfterEditingBackToTheProposalResetsTheSavedDraft() = runTest(dispatcher) {
        val source = Source()
        source.items[0] = item("a", "r1", "high", edited = true)
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("edited a", model.state.value.review?.draft)
        model.editPrompt("proposed a")
        model.closeReview(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("reset a" in source.calls)
        assertFalse(source.calls.any { it.startsWith("save") })
        assertEquals("Draft saved", model.state.value.message?.text)
    }

    @Test fun typingSavesTheDraftOnceItSettles() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
        model.editPrompt("m")
        dispatcher.scheduler.advanceTimeBy(300)
        model.editPrompt("mi")
        dispatcher.scheduler.advanceTimeBy(300)
        assertFalse(source.calls.any { it.startsWith("save") })
        dispatcher.scheduler.advanceUntilIdle()
        assertEquals(listOf("save a mi"), source.calls.filter { it.startsWith("save") })
        // Saving while typing is quiet and never blocks the Queue button.
        assertNull(model.state.value.message)
        assertTrue(model.state.value.working.isEmpty())

        model.closeReview(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(1, source.calls.count { it.startsWith("save") })
        assertEquals("Draft saved", model.state.value.message?.text)
    }

    @Test fun queueingFromReviewDoesNotAlsoSave() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
        model.editPrompt("mine")
        model.queueReviewed(); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("queue a||mine||true" in source.calls)
        assertFalse(source.calls.any { it.startsWith("save") })
    }

    @Test fun blankReviewedPromptsNeverQueueThePreviouslySavedDraft() = runTest(dispatcher) {
        for (blank in listOf("", " \t\n ")) {
            val source = Source()
            source.items[0] = item("a", "r1", "high", edited = true, prompt = "saved edit")
            val model = InboxViewModel(source, dispatcher)
            model.refresh(); dispatcher.scheduler.advanceUntilIdle()
            model.openReview("a"); dispatcher.scheduler.advanceUntilIdle()
            assertEquals("saved edit", model.state.value.review?.draft)
            model.editNote("keep this note")
            model.editPrompt(blank)
            model.queueReviewed(); dispatcher.scheduler.advanceUntilIdle()
            assertFalse(source.calls.any { it.startsWith("queue") || it.startsWith("save") })
            assertEquals(blank, model.state.value.review?.draft)
            assertEquals("keep this note", model.state.value.review?.note)
            assertEquals(ReviewTab.PROMPT, model.state.value.review?.tab)
            assertEquals("Enter a prompt before queueing.", model.state.value.message?.text)
            assertTrue(model.state.value.working.isEmpty())
            assertEquals("saved edit", model.state.value.reviewItem?.prompt)

            model.editPrompt("replacement")
            model.queueReviewed(); dispatcher.scheduler.advanceUntilIdle()
            assertTrue("queue a||replacement|keep this note|true" in source.calls)
        }
    }

    @Test fun aFlexibleQueuedJobDoesNotPromiseThePreferredAccountWillRunIt() = runTest(dispatcher) {
        val source = Source().apply { flexibleQueue = true }
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.openAccounts("a"); dispatcher.scheduler.advanceUntilIdle()
        model.queue("a"); dispatcher.scheduler.advanceUntilIdle()
        assertEquals("Queued · any of 2 profiles", model.state.value.message?.text)
    }

    @Test fun restoreBringsADismissedFollowupBack() = runTest(dispatcher) {
        val source = Source()
        source.items = mutableListOf(item("x", "r1", state = "dismissed"), item("y", "r1", state = "expired"))
        val model = InboxViewModel(source, dispatcher)
        model.selectFilter(InboxFilter.DONE); dispatcher.scheduler.advanceUntilIdle()
        model.restore("x"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("restore x" in source.calls)
        assertEquals(listOf("y"), model.state.value.list!!.items.map { it.id })
        assertEquals("Back in the inbox", model.state.value.message?.text)
    }

    @Test fun doneCardsDoNotMistakePreferredProfilesForActualExecutionAccounts() = runTest(dispatcher) {
        val source = Source()
        source.items = mutableListOf(item("q", "r1", state = "queued", queuedOn = "p2"), item("z", "r1", state = "queued", queuedOn = "p2"))
        val model = InboxViewModel(source, dispatcher)
        model.selectFilter(InboxFilter.DONE); dispatcher.scheduler.advanceUntilIdle()
        // The list has only preferred profiles, so Done cards remain simply "Queued".
        assertFalse(source.calls.any { it.startsWith("targets") })
        assertTrue(model.state.value.targets.isEmpty())
    }

    @Test fun theBadgeIsKnownOnlyOnceTheDesktopAnswered() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        assertNull(model.state.value.knownUnread)
        model.refreshSummary(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(2, model.state.value.knownUnread)
        model.markAllRead(); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(0, model.state.value.knownUnread)
    }

    @Test fun undoAfterDismissRestoresIt() = runTest(dispatcher) {
        val source = Source()
        val model = InboxViewModel(source, dispatcher)
        model.refresh(); dispatcher.scheduler.advanceUntilIdle()
        model.dismiss("b"); dispatcher.scheduler.advanceUntilIdle()
        assertEquals(InboxMessage("Dismissed", undoId = "b", undoRestores = true), model.state.value.message)
        model.undo("b"); dispatcher.scheduler.advanceUntilIdle()
        assertTrue("restore b" in source.calls)
        assertFalse(source.calls.any { it == "undo b" })
        assertEquals("Back in the inbox", model.state.value.message?.text)
    }
}
