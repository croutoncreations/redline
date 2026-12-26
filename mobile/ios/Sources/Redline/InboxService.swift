import Foundation
import RedlineCore
import RedlineMobileKit

extension CoreService: InboxService {
    func inbox(_ request: InboxRequest) throws -> String {
        try Task.checkCancellation()
        do {
            return try goResult { error in
                switch request {
                case .list(let filter): client.listFollowups(filter.states, error: error)
                case .summary: client.followupSummary(error)
                case .settings: client.followupSettings(error)
                case .targets(let id): client.followupTargets(id, error: error)
                case .read(let id):
                    if let id { client.markFollowupRead(id, error: error) }
                    else { client.markFollowupsRead(true, runID: "", error: error) }
                case .queue(let id, let profile, let prompt, let note, let reviewed):
                    client.queueFollowup(id, profileID: profile, prompt: prompt, note: note, now: false, reviewed: reviewed, error: error)
                case .snooze(let id, let duration): client.snoozeFollowup(id, duration: duration, error: error)
                case .dismiss(let id): client.dismissFollowup(id, reason: "", error: error)
                case .restore(let id): client.restoreFollowup(id, error: error)
                case .undo(let id): client.undoFollowup(id, error: error)
                case .save(let id, let prompt): client.saveFollowupPrompt(id, prompt: prompt, error: error)
                case .reset(let id): client.resetFollowupPrompt(id, error: error)
                }
            }
        } catch {
            let failure = error as NSError
            if case .list = request, CoreIsNotFound(failure) { throw InboxFailure.unsupported }
            if CoreAccountRefusalReason(failure).hasPrefix("review required") { throw InboxFailure.reviewRequired }
            throw CoreFailure(failure)
        }
    }
}
