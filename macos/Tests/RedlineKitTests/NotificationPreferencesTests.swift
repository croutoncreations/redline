import Foundation
import Testing
@testable import RedlineKit

private func freshDefaults() -> UserDefaults {
    UserDefaults(suiteName: "redline-notification-preferences-\(UUID().uuidString)")!
}

private func delivery(_ type: String) throws -> NotificationDelivery {
    try JSONDecoder().decode(NotificationDelivery.self, from: Data(#"{"id":1,"event_type":"\#(type)","payload":{}}"#.utf8))
}

private func run(_ state: String, outcome: String? = nil) -> RunNotificationEvent {
    RunNotificationEvent(runID: "r", taskID: "t", providerAccountID: "a", state: state, error: nil, outcome: outcome)
}

@Test func untouchedPreferencesKeepTheAlertsShownBeforeTheyExisted() throws {
    let preferences = NotificationPreferences(defaults: freshDefaults())
    for type in ["reset.announced", "reset.expiring", "firesale.started", "account.needs_login", "account.session_key_needed"] {
        #expect(try preferences.allows(delivery(type)), "\(type)")
    }
    for state in ["running", "completed", "failed"] {
        #expect(preferences.allows(run(state)), "\(state)")
    }
    #expect(try !preferences.allows(delivery("scheduler.error")))
}

@Test func jobProgressCanBeMutedWhileProblemsStillAlert() throws {
    let defaults = freshDefaults()
    let preferences = NotificationPreferences(defaults: defaults)
    preferences.setEnabled(false, for: .jobStarted)
    preferences.setEnabled(false, for: .jobCompleted)
    preferences.setEnabled(true, for: .schedulerErrors)

    let restored = NotificationPreferences(defaults: defaults)
    #expect(!restored.allows(run("running")))
    #expect(!restored.allows(run("completed")))
    #expect(restored.allows(run("failed")))
    #expect(!restored.allows(run("failed", outcome: "usage_limit_waiting")))
    for type in ["reset.redeem_failed", "account.needs_login", "scheduler.error", "primer.failed"] {
        #expect(try restored.allows(delivery(type)), "\(type)")
    }
}

@Test func announcementsAndBankedResetsAreMutedSeparately() throws {
    let preferences = NotificationPreferences(defaults: freshDefaults())
    preferences.setEnabled(false, for: .resetAnnouncements)
    #expect(try !preferences.allows(delivery("reset.announced")))
    for type in ["reset.expiring", "reset.redeemed", "reset.redeem_failed"] {
        #expect(try preferences.allows(delivery(type)), "\(type)")
    }
}

@Test func recordedRunEventsNeverDuplicateTheAppsOwnJobAlerts() throws {
    let preferences = NotificationPreferences(defaults: freshDefaults())
    for category in NotificationCategory.allCases { preferences.setEnabled(true, for: category) }
    for type in ["run.started", "run.completed", "run.failed", "unknown.event"] {
        #expect(try !preferences.allows(delivery(type)), "\(type)")
    }
}
