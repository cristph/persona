package persona.feature.settings

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.lang.reflect.Proxy
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.StandingAuthorizationList
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.PermissionMigrationSource
import persona.core.contracts.api.PermissionMigrationView
import persona.core.contracts.api.PermissionPolicyProjection
import persona.core.contracts.api.PermissionPolicyWrite
import persona.core.contracts.api.PermissionPreset
import persona.core.contracts.api.PermissionTier
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.contracts.api.permissionPresetPolicy
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.PermissionPolicyWrites

/**
 * The server saves a permission only when the request names its assistant, the default one included. The 3+1 page and the
 * four tiers an older hub gets both save to the assistant whose settings they loaded, and to no other.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp-xhdpi")
class AgentPermissionsOwnerTest {
    @get:Rule val rule = createComposeRule()

    /** The assistant picked in the app (null: the default, which its client does not name) and the owner of its settings. */
    private val selections = listOf(null to "assistant", "work" to "work")

    @Test fun tierIsSavedToTheLoadedAssistantAndReadBack() = runBlocking {
        for ((selected, owner) in selections) {
            val hub = TwoAssistants(::tierSettings)
            val page = AgentPermissionsModel(models = null, assistant = hub.client(selected))
            page.load()

            page.saveUnifiedTier(PermissionTier.FullAccess, confirmFullAccess = false)
            assertTrue("Full access is not sent before it is confirmed", hub.writes.isEmpty())

            page.saveUnifiedTier(PermissionTier.FullAccess, confirmFullAccess = true)
            assertEquals(
                listOf(owner to AssistantConfigUpdate(permissionTier = PermissionTier.FullAccess, confirmAutonomous = true)),
                hub.writes,
            )
            assertFalse(page.state.value.noticeError)

            val reopened = AgentPermissionsModel(models = null, assistant = hub.client(selected))
            reopened.load()
            assertEquals(PermissionTier.FullAccess, reopened.state.value.unifiedTier)
            assertEquals(PermissionTier.Default, hub.savedByOther(owner).permissionTier)
        }
    }

    @Test fun policyIsSavedToTheLoadedAssistantAndReadBack() = runBlocking {
        for ((selected, owner) in selections) {
            val hub = TwoAssistants(::policySettings)
            val page = PermissionPolicyModel(hub.client(selected))
            page.load()
            page.selectPreset(PermissionPreset.FullCustody)

            page.save()
            assertTrue(page.state.value.confirming)
            page.cancelEscalation()
            assertTrue("a cancelled confirmation sends nothing", hub.writes.isEmpty())

            page.save()
            page.confirmEscalation()
            assertEquals(
                listOf(owner to AssistantConfigUpdate(
                    permissionPolicy = PermissionPolicyWrite.Preset(PermissionPreset.FullCustody), confirmAutonomous = true,
                )),
                hub.writes,
            )
            assertFalse(page.state.value.noticeError)

            val reopened = PermissionPolicyModel(hub.client(selected))
            reopened.load()
            assertEquals(PermissionPreset.FullCustody, reopened.state.value.savedPreset)
            assertEquals(PermissionPreset.StrictControl, hub.savedByOther(owner).permissionPolicy?.preset)
        }
    }

    @Test fun aSaveDoesNotFollowADefaultThatChangedAfterTheSettingsWereLoaded() = runBlocking {
        val tiers = TwoAssistants(::tierSettings)
        val tierPage = AgentPermissionsModel(models = null, assistant = tiers.client())
        tierPage.load()
        tiers.default = "work"
        tierPage.saveUnifiedTier(PermissionTier.AcceptEdits, confirmFullAccess = false)
        assertEquals(listOf("assistant"), tiers.writes.map { it.first })
        assertEquals(PermissionTier.Default, tiers.saved.getValue("work").permissionTier)

        val policies = TwoAssistants(::policySettings)
        val policyPage = PermissionPolicyModel(policies.client())
        policyPage.load()
        policies.default = "work"
        policyPage.downgradeToStrictControl()
        assertEquals(listOf("assistant"), policies.writes.map { it.first })
    }

    @Test fun aRefreshFromAnotherAssistantDropsTheUnsavedPolicyAndItsConfirmation() = runBlocking {
        val hub = TwoAssistants(::policySettings)
        val page = PermissionPolicyModel(hub.client())
        page.load()
        page.selectPreset(PermissionPreset.FullCustody)
        page.save()
        assertTrue(page.state.value.confirming)

        page.load()
        assertTrue("the same assistant's refresh keeps the open confirmation", page.state.value.confirming)
        assertTrue(page.state.value.dirty)

        hub.default = "work"
        page.load()
        assertFalse(page.state.value.confirming)
        assertFalse(page.state.value.dirty)
        page.confirmEscalation()
        page.save()
        assertTrue("one assistant's choice is never saved to another", hub.writes.isEmpty())
    }

    @Test fun settingsThatStartOrStopNamingTheirOwnerDropTheUnsavedPolicyAndItsConfirmation() = runBlocking {
        for ((before, after) in listOf("assistant" to null, null to "assistant")) {
            val hub = TwoAssistants(::policySettings)
            fun answerAs(owner: String?) { hub.saved["assistant"] = policySettings("assistant").copy(manager = owner) }
            answerAs(before)
            val page = PermissionPolicyModel(hub.client())
            page.load()
            page.selectPreset(PermissionPreset.FullCustody)
            page.save()
            page.load()
            assertTrue("$before again keeps the open confirmation", page.state.value.confirming)

            answerAs(after)
            page.load()
            assertFalse("$before to $after", page.state.value.confirming)
            assertFalse("$before to $after", page.state.value.dirty)
            page.downgradeToStrictControl()
            assertEquals("the save names the owner this answer named, if any", listOf(after), hub.writes.map { it.first })
        }
    }

    @Test fun settingsThatNameNoOwnerAreNotGivenOneAndARefusalKeepsTheSavedPermission() = runBlocking {
        val tiers = TwoAssistants { tierSettings(it).copy(manager = null) }
        val tierPage = AgentPermissionsModel(models = null, assistant = tiers.client())
        tierPage.load()
        tierPage.saveUnifiedTier(PermissionTier.AcceptEdits, confirmFullAccess = false)
        assertEquals("sent once, as the page's client sends it", listOf<String?>(null), tiers.writes.map { it.first })
        assertEquals(PermissionTier.Default, tierPage.state.value.unifiedTier)
        assertTrue(tierPage.state.value.noticeError)
        assertFalse(tierPage.state.value.saving)

        val policies = TwoAssistants { policySettings(it).copy(manager = null) }
        val policyPage = PermissionPolicyModel(policies.client())
        policyPage.load()
        policyPage.downgradeToStrictControl()
        assertEquals(listOf<String?>(null), policies.writes.map { it.first })
        assertEquals(PermissionPreset.StrictControl, policyPage.state.value.savedPreset)
        assertNull(policyPage.state.value.pendingConfirmation)
        assertTrue(policyPage.state.value.noticeError)
    }

    @Test fun anAnswerForThePreviousAssistantIsNotAppliedToTheOneShownNow() = runBlocking {
        val askToConfirm = HubFailure(
            HubError.Server, status = 400, code = PermissionPolicyWrites.PERMISSION_POLICY_CONFIRMATION_REQUIRED,
        )
        for (refusal in listOf(null, askToConfirm, HubFailure(HubError.Server, status = 400))) {
            for (switched in listOf(false, true)) {
                val hub = TwoAssistants { policySettings(it, PermissionPreset.FullCustody) }
                val page = PermissionPolicyModel(hub.client())
                page.load()
                page.selectPreset(PermissionPreset.DeveloperVelocity)
                hub.duringWrite = {
                    if (switched) hub.default = "work"
                    page.load()
                    refusal?.let { throw it }
                }
                page.save()

                val case = "switched=$switched refusal=${refusal?.code ?: refusal?.status}"
                val shown = page.state.value
                assertEquals(case, listOf("assistant"), hub.writes.map { it.first })
                assertFalse(case, shown.saving)
                assertEquals(case, if (switched) "work" else "assistant", shown.manager)
                assertEquals(case, !switched && refusal === askToConfirm, shown.confirming)
                if (!switched) continue
                assertEquals(case, PermissionPreset.FullCustody, shown.savedPreset)
                assertNull(case, shown.notice)
                page.confirmEscalation()
                assertEquals("$case: nothing is left to confirm", 1, hub.writes.size)
            }
        }
    }

    @Test fun aTierChosenOnAPageOfAnotherAssistantOrBeforeLoadingIsNotSaved() = runBlocking {
        val hub = TwoAssistants(::tierSettings)
        val page = AgentPermissionsModel(models = null, assistant = hub.client())
        page.load()
        val shown = page.state.value

        hub.default = "work"
        page.load()
        page.saveUnifiedTier(PermissionTier.FullAccess, confirmFullAccess = true, shown = shown)
        val switchedTo = AgentPermissionsModel(models = null, assistant = hub.client("work"))
        switchedTo.saveUnifiedTier(PermissionTier.Auto, confirmFullAccess = false, shown = shown)
        switchedTo.saveUnifiedTier(PermissionTier.Auto, confirmFullAccess = false)
        assertTrue(hub.writes.isEmpty())

        page.saveUnifiedTier(PermissionTier.FullAccess, confirmFullAccess = true, shown = page.state.value)
        assertEquals(listOf("work"), hub.writes.map { it.first })
    }

    @Test fun theTierShownComesFromTheSettingsASaveGoesTo() = runBlocking {
        // The default changed between the two reads: the catalog, which names no assistant, has the other one's tier.
        val models = object : ModelConfiguration by unexpected() {
            override suspend fun catalog() = ModelCatalog(permissionTier = PermissionTier.Auto)
        }
        val hub = TwoAssistants(::tierSettings)
        val page = AgentPermissionsModel(models, hub.client())
        page.load()
        assertEquals(PermissionTier.Default, page.state.value.unifiedTier)
        page.saveUnifiedTier(PermissionTier.Auto, confirmFullAccess = false)
        assertEquals(listOf("assistant"), hub.writes.map { it.first })

        val older = AgentPermissionsModel(models, TwoAssistants { AssistantConfig(manager = it) }.client())
        older.load()
        assertEquals("settings without a tier keep the catalog's", PermissionTier.Auto, older.state.value.unifiedTier)
        assertTrue(older.state.value.unifiedTierExplicit)
    }

    @Test fun aRefreshFromAnotherAssistantClosesTheFullAccessConfirmationAndSavesNothing() {
        val hub = TwoAssistants(::tierSettings)
        val management = hub.client()
        // Its catalog cannot be read, so the page keeps offering Reload.
        val models = object : ModelConfiguration by unexpected() {}
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Box(Modifier.width(400.dp).height(1200.dp)) {
                    StandingAuthorizationsPage(NoGrants, emptyList(), onBack = {}, models = models, assistantManagement = management)
                }
            }
        }
        /** Starts a reload. Completing the result delivers the other assistant's settings. */
        fun reload(): CompletableDeferred<Unit> {
            val arrival = CompletableDeferred<Unit>()
            rule.runOnIdle { hub.beforeRead = { arrival.await() } }
            rule.onNodeWithText("Reload").performClick()
            return arrival
        }
        fun deliver(arrival: CompletableDeferred<Unit>) = rule.runOnIdle {
            hub.default = if (hub.default == "work") "assistant" else "work"
            arrival.complete(Unit)
        }
        fun chooseFullAccess() {
            rule.onNodeWithTag("unified-permission-tier-bypassPermissions").performClick()
            rule.onNodeWithTag("unified-full-access-confirm").assertIsDisplayed()
        }

        val first = reload()
        chooseFullAccess()
        deliver(first)
        rule.onAllNodesWithTag("unified-full-access-confirm").assertCountEquals(0)

        // The settings have arrived, but the page still shows the previous assistant when the owner taps.
        for (fullAccess in listOf(true, false)) {
            val arrival = reload()
            if (fullAccess) chooseFullAccess()
            rule.mainClock.autoAdvance = false
            deliver(arrival)
            val tapped = if (fullAccess) rule.onNodeWithText("Enable Full access") else rule.onNodeWithTag("unified-permission-tier-auto")
            tapped.performSemanticsAction(SemanticsActions.OnClick)
            rule.mainClock.autoAdvance = true
            rule.onAllNodesWithTag("unified-full-access-confirm").assertCountEquals(0)
            rule.runOnIdle { assertTrue("fullAccess=$fullAccess", hub.writes.isEmpty()) }
        }

        chooseFullAccess()
        rule.onNodeWithText("Enable Full access").performClick()
        rule.runOnIdle { assertEquals(listOf("work"), hub.writes.map { it.first }) }
    }

    @Test fun aTierPickedAfterSwitchingAssistantsIsSavedToTheOneShown() {
        val hub = TwoAssistants(::tierSettings)
        var management by mutableStateOf(hub.client())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Box(Modifier.width(400.dp).height(1200.dp)) {
                    StandingAuthorizationsPage(NoGrants, emptyList(), onBack = {}, assistantManagement = management)
                }
            }
        }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("unified-permission-tier-auto").fetchSemanticsNodes().isNotEmpty() }
        rule.runOnIdle { management = hub.client("work") }
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("unified-permission-tier-auto").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("unified-permission-tier-auto").performClick()
        rule.waitUntil(5_000) { hub.writes.isNotEmpty() }
        rule.runOnIdle { assertEquals(listOf("work"), hub.writes.map { it.first }) }
    }

    @Test fun fullAccessConfirmationClosesWhenAnotherAssistantIsShown() {
        val hub = TwoAssistants(::tierSettings)
        var management by mutableStateOf(hub.client())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Box(Modifier.width(400.dp).height(1200.dp)) {
                    StandingAuthorizationsPage(NoGrants, emptyList(), onBack = {}, assistantManagement = management)
                }
            }
        }
        fun chooseFullAccess() {
            rule.waitUntil(5_000) {
                rule.onAllNodesWithTag("unified-permission-tier-bypassPermissions").fetchSemanticsNodes().isNotEmpty()
            }
            rule.onNodeWithTag("unified-permission-tier-bypassPermissions").performClick()
            rule.onNodeWithTag("unified-full-access-confirm").assertIsDisplayed()
        }

        chooseFullAccess()
        rule.runOnIdle { management = hub.client("work") }
        rule.waitForIdle()
        rule.onAllNodesWithTag("unified-full-access-confirm").assertCountEquals(0)
        rule.runOnIdle { assertTrue(hub.writes.isEmpty()) }

        chooseFullAccess()
        rule.onNodeWithText("Enable Full access").performClick()
        rule.waitUntil(5_000) { hub.writes.isNotEmpty() }
        rule.runOnIdle { assertEquals(listOf("work"), hub.writes.map { it.first }) }
    }
}

private fun tierSettings(owner: String) = AssistantConfig(
    manager = owner,
    permissionTier = PermissionTier.Default,
    permissionTierExplicit = true,
    permissionTiers = PermissionTier.ALL,
)

private fun policySettings(owner: String, preset: PermissionPreset = PermissionPreset.StrictControl) = AssistantConfig(
    manager = owner,
    permissionPolicy = projection(preset),
    permissionMigration = PermissionMigrationView(
        source = PermissionMigrationSource.ExplicitPolicy, legacyMixed = false, reconciliationRequired = false,
    ),
)

private fun projection(preset: PermissionPreset) =
    PermissionPolicyProjection(preset, checkNotNull(permissionPresetPolicy(preset)))

/** Two assistants behind one hub that refuses, as the server does, a permission write that names neither. */
private class TwoAssistants(settings: (String) -> AssistantConfig) {
    val saved = listOf("assistant", "work").associateWith(settings).toMutableMap()
    val writes = mutableListOf<Pair<String?, AssistantConfigUpdate>>()
    var default = "assistant"
    var beforeRead: suspend () -> Unit = {}

    /** Runs once a write has reached the hub, before its answer arrives. */
    var duringWrite: suspend () -> Unit = {}

    fun savedByOther(owner: String): AssistantConfig = saved.entries.single { it.key != owner }.value

    /** What Settings holds for the picked assistant; the default's names none. */
    fun client(named: String? = null): AssistantManagement = Client(named)

    private inner class Client(private val named: String?) : AssistantManagement by unexpected() {
        override fun forManager(manager: String?): AssistantManagement = Client(manager?.takeIf(String::isNotBlank))

        override suspend fun config(): AssistantConfig {
            beforeRead()
            return saved.getValue(named ?: default)
        }

        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            writes += named to update
            val owner = named ?: throw HubFailure(HubError.Server, status = 400)
            val policy = update.permissionPolicy as PermissionPolicyWrite.Preset?
            val answer = saved.getValue(owner).let { current ->
                current.copy(
                    permissionTier = update.permissionTier ?: current.permissionTier,
                    permissionPolicy = policy?.let { projection(it.preset) } ?: current.permissionPolicy,
                )
            }
            duringWrite()
            saved[owner] = answer
            return answer
        }
    }
}

private inline fun <reified T : Any> unexpected(): T = Proxy.newProxyInstance(
    T::class.java.classLoader, arrayOf(T::class.java),
) { _, method, _ -> error("unexpected ${method.name}") } as T

private object NoGrants : StandingAuthorizationsSource {
    override val hubIdentity: StateFlow<String> = MutableStateFlow("hub")
    override fun pinned(): StandingAuthorizationsSource = this
    override suspend fun list() = StandingAuthorizationList(1, emptyList())
    override suspend fun revoke(id: String) = error("unexpected revoke")
}
