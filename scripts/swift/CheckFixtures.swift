// Offline: decodes the daily brief's examples of docs/API.md with the Swift mirror and the app's decoder, and asserts the
// facts each example is for. No stack involved. scripts/check_swift.sh extracts the blocks annotated
// `<!-- type: model.CoachBrief -->` (nine, in the order of the doc: build, ease, calibrating, paused, guardrail, no food
// log, not set up, stale, no recovery) and the one annotated `<!-- type: []model.CoachDecision -->` into COACH_FIXTURES, and
// the note's and the AI consent's blocks (D366–D369): four `model.CoachPlus` (ready, pending, unavailable, discarded), one
// `model.CoachNote`, one `[]model.CoachNote`, one `[]model.CoachReason` and one `model.AIConsent`. Meal recognition and the
// AI consent per purpose (D370–D374): five `model.NutritionRecognitionDraft` (ready, no_food, failed with timeout, expired,
// confirmed), two `model.AIConsentPurposeState` (a meal_photo granted, a purpose never asked), the one request body each of
// `model.NutritionRecognitionImagePost` and `model.NutritionRecognitionConfirm` (encoded from Swift values and compared with
// the doc's JSON) and the one strict `model.User` block (GET /v1/me).
import Foundation

guard let dir = env["COACH_FIXTURES"] else { print("✗ COACH_FIXTURES is not set"); exit(1) }

func expect(_ ok: Bool, _ what: String) {
    if !ok { print("✗ \(what)"); exit(1) }
}

func data(_ name: String) -> Data {
    guard let d = FileManager.default.contents(atPath: "\(dir)/\(name)") else { print("✗ \(name) is missing"); exit(1) }
    return d
}

func decodeFixture<T: Decodable>(_ type: T.Type, _ name: String, from raw: Data? = nil) -> T {
    do {
        let v = try decoder.decode(T.self, from: raw ?? data(name))
        return v
    } catch {
        print("✗ \(T.self) ← \(name): \(error)")
        exit(1)
    }
}

let names = ["build", "ease", "calibrating", "paused", "guardrail", "no food log", "not set up", "stale", "no recovery"]
var briefs: [CoachBrief] = []
for (i, n) in names.enumerated() {
    briefs.append(decodeFixture(CoachBrief.self, "brief_\(i + 1).json"))
    print("✓ CoachBrief ← \(n)")
}
let build = briefs[0], ease = briefs[1], calibrating = briefs[2], paused = briefs[3], guardrail = briefs[4]
let noFood = briefs[5], notSetUp = briefs[6], stale = briefs[7], noRecovery = briefs[8]

// 1. Mara: a build day.
expect(build.stance == .build, "build: stance")
expect(build.train.strainTarget?.min == 11.2 && build.train.strainTarget?.max == 15.2, "build: range 11.2–15.2")
expect(build.confidence.overall == .high, "build: overall high")
expect(build.fuel?.sessionClass == .moderate && build.fuel?.sessionClassSource == .target, "build: class MODERATE from the target")
expect(build.fuel?.delta?.carbG == 40 && build.fuel?.delta?.reason == .sessionClass, "build: +40 g carbohydrate, session_class")

// 2. Jonas: an ease day.
expect(ease.stance == .ease, "ease: stance")
expect(ease.train.strainTarget?.min == 6.7 && ease.train.strainTarget?.max == 10.7, "ease: range 6.7–10.7")
expect(ease.confidence.recovery == .estimated, "ease: recovery estimated (a check-in)")
expect(ease.confidence.overall == .medium, "ease: overall medium")
expect(ease.train.shift.contains(.fuelLow) && ease.train.shift.contains(.loadAboveUsual), "ease: shift has fuel_low and load_above_usual")
expect(ease.fuel?.deficit == .loosened && ease.fuel?.deficitReason == .signals, "ease: deficit loosened by signals")
expect(ease.fuel?.deficitSignals == [.loadAboveUsual, .fuelLow], "ease: the two signals, load_above_usual and fuel_low (recovery 52 is not low)")
expect(ease.fuel?.energyKcal == 2900 && ease.fuel?.proteinG == 182 && ease.fuel?.carbG == 398 && ease.fuel?.fatG == 64, "ease: SCORING F2's loosened plan 2,900 / 182 / 398 / 64")
expect(ease.fuel?.delta?.energyKcal == 250 && ease.fuel?.delta?.proteinG == 0 && ease.fuel?.delta?.carbG == 50 && ease.fuel?.delta?.fatG == 5 && ease.fuel?.delta?.reason == .deficitLoosened, "ease: delta +250 / 0 / +50 / +5, deficit_loosened")
expect(ease.yesterday?.effect == [.targetLowered, .deficitLoosened], "ease: yesterday's effect target_lowered, deficit_loosened")
expect(ease.fuel?.sessionClass == .zone2Low, "ease: class ZONE2_LOW from the target")
expect(ease.levers.count == 2 && ease.levers[0].code == .eatToPlan && ease.levers[0].days == 2, "ease: levers eat_to_plan 2 days, sleep_window")
expect(ease.yesterday?.stance == .hold && ease.yesterday?.effect.count == 2, "ease: yesterday's stance and effect")

// 3. Calibrating: a calibration and no target.
expect(calibrating.calibration?.loadDays == 9 && calibrating.calibration?.loadDaysNeeded == 21, "calibrating: load days 9 of 21")
expect(calibrating.calibration?.nights == 4 && calibrating.calibration?.nightsNeeded == 7, "calibrating: nights 4 of 7")
expect(calibrating.train.strainTarget == nil, "calibrating: no target")
expect(calibrating.stance == .hold && calibrating.confidence.overall == .low, "calibrating: hold, overall low")
expect(calibrating.fuel?.sessionClass == .rest && calibrating.fuel?.sessionClassSource == .noSource, "calibrating: REST, source none")

// 4. Paused: the status.
expect(paused.stance == .paused && paused.train.strainTarget == nil, "paused: no target")
expect(paused.reasons.contains { $0.code == .statusSick && $0.pillar == nil }, "paused: status_sick with a null pillar")
expect(paused.fuel?.deficitReason == .protective, "paused: protective plan")

// 5. Guardrail day.
expect(guardrail.stance == .recover, "guardrail: recover")
expect(guardrail.train.strainTarget?.min == 6.0 && guardrail.train.strainTarget?.max == 10.0, "guardrail: capped to 6.0–10.0")
expect(guardrail.guardrails.count == 1 && guardrail.guardrails[0].code == .availabilityRed && guardrail.guardrails[0].since == "2027-01-16", "guardrail: availability_red since 2027-01-16")
expect(guardrail.guardrails[0].clearsWhen.code == .eatToPlan && guardrail.guardrails[0].clearsWhen.days == nil, "guardrail: clears_when eat_to_plan, no day count")
expect(guardrail.guardrails[0].changed.count == 4, "guardrail: four changes")
expect(guardrail.train.shift == [.fuelLow, .availabilityRed], "guardrail: the fuel shift, then the cap")

// Levers as SCORING.md pins them.
expect(calibrating.levers.map(\.code) == [.sleepWindow], "calibrating: lever sleep_window")
expect(notSetUp.levers.map(\.code) == [.sleepWindow], "not set up: lever sleep_window")
expect(guardrail.levers.map(\.code) == [.eatToPlan, .sleepWindow] && guardrail.levers[0].days == nil, "guardrail: eat_to_plan without a day count, sleep_window")
expect(paused.levers.isEmpty, "paused: no levers")

// 6. No food log: the fuel pillar is missing.
expect(noFood.confidence.fuel == .missing && noFood.confidence.overall == .medium, "no food log: fuel missing, overall medium")
expect(noFood.stance == .build && noFood.train.strainTarget?.min == 11.0 && noFood.train.strainTarget?.max == 15.0, "no food log: build 11.0–15.0")

// 7. Not set up: no plan.
expect(notSetUp.fuel == nil, "not set up: fuel nil")
expect(notSetUp.setup.state == .notStarted && notSetUp.setup.missing == [.goal, .height, .weight], "not set up: not_started, goal, height, weight")
expect(notSetUp.stance == .hold && notSetUp.train.strainTarget?.min == 9.5 && notSetUp.train.strainTarget?.max == 13.5, "not set up: hold 9.5–13.5")

// 8. Stale: only this one.
expect(stale.stale && stale.day == "2027-01-17", "stale: true on the day before")
for (i, b) in briefs.enumerated() where i != 7 { expect(!b.stale, "\(names[i]): stale must be false") }

// 9. No recovery.
expect(noRecovery.confidence.recovery == .missing, "no recovery: recovery missing")
expect(noRecovery.train.strainTarget == nil && noRecovery.stance != .build, "no recovery: no target, not build")
expect(noRecovery.levers.contains { $0.code == .checkIn }, "no recovery: lever check_in")

// The rules the app may rely on, over every example.
for (i, b) in briefs.enumerated() {
    let n = names[i]
    if b.confidence.overall == .low { expect(b.stance != .build, "\(n): a low overall confidence is never build") }
    if b.stance == .build {
        expect(b.train.strainTarget != nil && b.calibration == nil && b.guardrails.isEmpty, "\(n): build has a range, no calibration, no guardrail")
        expect(!b.train.shift.contains(.loadAboveUsual) && !b.train.shift.contains(.fuelLow) && !b.train.shift.contains(.availabilityRed), "\(n): build has no downward shift")
    }
    if b.stance == .paused { expect(b.train.strainTarget == nil, "\(n): paused has no range") }
    if let r = b.train.strainTarget { expect(abs((r.max - r.min) - 4.0) < 0.0001 && r.min >= 0 && r.max <= 21, "\(n): range is 4.0 wide inside 0–21") }
    if b.fuel == nil { expect(b.confidence.fuel == .missing, "\(n): no plan means fuel missing") }
    if b.setup.missing.contains(.consent) {
        expect(b.fuel == nil, "\(n): no consent means no plan")
        // Codex r2 on #316, finding 2: the check also withholds what the decision log projects into yesterday.
        if let y = b.yesterday {
            expect(y.stance == nil && y.energyKcal == nil && y.energyTargetKcal == nil, "\(n): no consent means no stored stance or intake for yesterday")
            expect(!y.effect.contains(.deficitPaused) && !y.effect.contains(.deficitLoosened) && !y.effect.contains(.carbsRaised), "\(n): no consent means no fuel effect from yesterday")
        }
    }
    if !b.guardrails.isEmpty { expect(b.confidence.fuel == .measured, "\(n): a guardrail needs the fuel pillar measured") }
    if b.confidence.fuel == .missing {
        // No log, no signal (Codex r1 on #316, finding 1): without 2 counting days nothing from fuel moves the brief.
        expect(b.stance != .recover && b.guardrails.isEmpty, "\(n): fuel missing is never recover and has no guardrail")
        expect(!b.train.shift.contains(.fuelLow) && !b.train.shift.contains(.availabilityRed), "\(n): fuel missing has no fuel shift")
        expect(!b.reasons.contains { $0.pillar == .fuel }, "\(n): fuel missing has no fuel reason")
    }
    if b.stance == .recover { expect(b.confidence.fuel == .measured, "\(n): recover needs the fuel pillar measured") }
    if let f = b.fuel {
        expect((f.deficit == .paused || f.deficit == .loosened) == (f.deficitReason != nil), "\(n): deficit_reason exactly when paused or loosened")
        expect(f.deficit != .loosened || f.deficitReason == .signals, "\(n): loosened always has the reason signals")
        expect((f.deficitReason == .signals) == !f.deficitSignals.isEmpty, "\(n): deficit_signals is non-empty exactly when the reason is signals")
        if f.deficitReason == .signals { expect(f.deficitSignals.count == (f.deficit == .loosened ? 2 : 3), "\(n): two signals loosen, three pause") }
        if f.deficitSignals.contains(.fuelLow) { expect(b.confidence.fuel == .measured, "\(n): the fuel_low signal needs the fuel pillar measured") }
    }
    expect(b.levers.count <= 2, "\(n): at most two levers")
    if b.calibration != nil { expect(b.confidence.overall != .high && b.stance != .build, "\(n): calibrating is never high or build") }
}
print("✓ the facts of the nine briefs")

// An open enum: a stance a later server adds still decodes, and so does an unknown reason code.
var later = String(data: data("brief_2.json"), encoding: .utf8)!
expect(later.contains("\"stance\": \"ease\""), "brief_2 has the stance to replace")
later = later.replacingOccurrences(of: "\"stance\": \"ease\"", with: "\"stance\":\"later_value\"")
later = later.replacingOccurrences(of: "\"code\": \"fuel_low\"", with: "\"code\": \"a_later_reason\"")
let unknown = decodeFixture(CoachBrief.self, "an unknown stance", from: Data(later.utf8))
expect(unknown.stance.rawValue == "later_value" && unknown.stance != .build && unknown.stance != .hold, "an unknown stance keeps its raw value")
expect(unknown.reasons.contains { $0.code.rawValue == "a_later_reason" }, "an unknown reason code keeps its raw value")
print("✓ an unknown stance and reason code still decode")

// GET /v1/coach/decisions.
let decisions = decodeFixture([CoachDecision].self, "decisions.json")
expect(decisions.count == 1 && decisions[0].brief.day == decisions[0].day, "decisions: one row, the brief's day is the row's")
expect(decisions[0].outcome?.energyTargetKcal == 2305 && decisions[0].outcome?.athleteStatus == nil, "decisions: the outcome")
expect(!decisions[0].brief.stale, "decisions: a stored brief is not stale")
print("✓ [CoachDecision] ← decisions.json")

// D366–D369: the brief's new fields on every example, and the note, the AI consent and the recovery reasons.
for (i, b) in briefs.enumerated() {
    expect(b.plus == nil, "\(names[i]): plus is null until the coach service (C2)")
    expect(b.reasons.allSatisfy { $0.source == nil }, "\(names[i]): source is null until C2")
}
expect(decisions[0].brief.plus == nil, "decisions: a stored brief has plus null (the log is the free brief)")

let readyPlus = decodeFixture(CoachPlus.self, "plus_1.json")
expect(readyPlus.noteState == .ready && readyPlus.unavailableReason == nil && readyPlus.note != nil, "plus ready: a note, no reason")
if let n = readyPlus.note {
    expect(n.generatedBy == .ai && n.model == "claude-haiku-5-5" && n.language == "en" && n.stance == .ease && n.kind == .daily, "plus ready: written by AI, Haiku, English, ease, daily")
    for s in n.segments {
        expect((s.text != nil) != (s.ref != nil), "note: exactly one of text and ref")
        expect((s.ref != nil) == (s.value != nil && s.unit != nil), "note: value and unit exactly when ref is")
        expect((s.ref != nil) || (s.value == nil && s.unit == nil), "note: a text segment has no value or unit")
        if let t = s.text { expect(t.rangeOfCharacter(from: .decimalDigits) == nil, "note: a text segment holds no digit") }
    }
    let refs = n.segments.filter { $0.ref != nil }
    // Codex r1 and r2 on #330: fuel_low.days counts the qualifying days averaged, so the note cites the average
    // (fuel_low.value) across them, never a span ("over the last").
    expect(refs.count == 4 && refs[0].value == 810 && refs[0].unit == .loadWeekly && refs[1].value == 600 && refs[2].value == 3 && refs[2].unit == .days && refs[3].value == -640 && refs[3].unit == .kcalPerDay, "plus ready: the refs 810, 600 load_weekly, 3 days and -640 kcal_per_day")
    // Rendered the way the app does: the text and the values, in order (no unit words here: the app adds them).
    let plain = n.segments.map { $0.text ?? String(Int($0.value ?? 0)) }.joined()
    expect(plain.hasPrefix("Your load over the past week is 810, above your usual 600, and across the 3 you logged in full, your balance against your plan averaged -640. With both showing,"), "plus ready: the segments read as one paragraph")
    expect(!plain.contains("under your plan for"), "plus ready: never a count of days below the plan")
}
let pendingPlus = decodeFixture(CoachPlus.self, "plus_2.json")
expect(pendingPlus.noteState == .pending && pendingPlus.note == nil && pendingPlus.unavailableReason == nil, "plus pending: no note")
let unavailablePlus = decodeFixture(CoachPlus.self, "plus_3.json")
expect(unavailablePlus.noteState == .unavailable && unavailablePlus.unavailableReason == .aiConsentRequired && unavailablePlus.note == nil, "plus unavailable: ai_consent_required, no note")
let discardedPlus = decodeFixture(CoachPlus.self, "plus_4.json")
expect(discardedPlus.noteState == .discarded && discardedPlus.note == nil && discardedPlus.unavailableReason == nil, "plus discarded: no note")
// An open enum: a state, a reason and a unit a later server adds still decode.
let laterPlus = decodeFixture(CoachPlus.self, "a later state", from: Data("{\"note_state\":\"later_state\",\"unavailable_reason\":\"later_reason\",\"note\":null}".utf8))
expect(laterPlus.noteState.rawValue == "later_state" && laterPlus.unavailableReason?.rawValue == "later_reason", "an unknown note state and reason keep their raw values")
let germanNote = decodeFixture(CoachNote.self, "note.json")
expect(germanNote.language == "de" && germanNote.generatedBy == .ai && germanNote.segments.count == 3 && germanNote.segments[1].unit == .g, "note: the German rest-day note")
let exported = decodeFixture([CoachNote].self, "notes.json")
expect(exported.count == 2 && exported[0].day < exported[1].day && exported[0].id == germanNote.id, "notes: oldest day first")
let recoveryReasons = decodeFixture([CoachReason].self, "reasons.json")
expect(recoveryReasons.count == 3 && recoveryReasons[0].usual == 64 && recoveryReasons[0].source == .wearable && recoveryReasons[1].source == .checkin && recoveryReasons[2].usual == nil, "reasons: the recovery's usual and source as C2 serves them")
let aiConsent = decodeFixture(AIConsent.self, "ai_consent.json")
expect(aiConsent.choice == .granted && aiConsent.policyVersion == "2027-01-15", "ai consent: granted to 2027-01-15")
// Codex r1 on #330: a granted carries the revision its screen read; the wire key is "revision".
let postEncoder = JSONEncoder()
postEncoder.keyEncodingStrategy = .convertToSnakeCase
let grantBody = String(data: try! postEncoder.encode(AIConsentPost(choice: .granted, policyVersion: "2027-01-15", appVersion: "1.3.0 (58)", revision: "Yq3v9TzKmP2w")), encoding: .utf8)!
expect(grantBody.contains("\"revision\":\"Yq3v9TzKmP2w\"") && grantBody.contains("\"policy_version\":\"2027-01-15\""), "ai consent: a granted sends its revision")
// Codex r2 on #330: a declined without a revision omits the key, which the server's schema allows (not required).
let declineBody = String(data: try! postEncoder.encode(AIConsentPost(choice: .declined, policyVersion: "2027-01-15", appVersion: "1.3.0 (58)")), encoding: .utf8)!
expect(!declineBody.contains("revision") && declineBody.contains("\"choice\":\"declined\""), "ai consent: a declined without a revision omits the key")
print("✓ CoachPlus, CoachNote, [CoachNote], the recovery reasons and AIConsent ← the examples")
print("✓ every brief fixture of docs/API.md decodes with the mirror")

// ---- D370–D374: meal recognition from a photo and the AI consent per purpose ----

// The current example has the meal-photo choice and recognition memory setting.
let meToday = decodeFixture(User.self, "user.json")
expect(meToday.aiConsents?["meal_photo"]?.revision == "Yq3v9TzKmP2w" &&
       meToday.aiConsents?["meal_photo"]?.choice == nil, "user: the meal-photo choice is unasked and has a revision")
expect(meToday.recognitionMemory?.enabled == true && meToday.recognitionMemory?.applies == false,
       "user: learning defaults on and needs meal-photo consent")
expect(meToday.aiConsent == nil && meToday.aiConsentRevision == nil, "user: ai_consent and its revision are null until C2")
var userJSON = object(data("user.json"))
userJSON["ai_consents"] = NSNull()
userJSON.removeValue(forKey: "recognition_memory")
let olderUser = decodeFixture(User.self, "older user", from: try! JSONSerialization.data(withJSONObject: userJSON))
expect(olderUser.aiConsents == nil && olderUser.recognitionMemory == nil, "older user: null AI consents and absent memory still decode")
let mapJSON = #"{"coach": {"choice": "granted", "policy_version": "2027-01-15", "decided_at": "2027-01-18T07:12:30Z", "revision": "Yq3v9TzKmP2w"}, "meal_photo": {"choice": null, "policy_version": null, "decided_at": null, "revision": "Kd82nQp4WxT7"}, "a_later_purpose": {"choice": "later_choice", "policy_version": "2027-01-15", "decided_at": "2027-01-18T07:12:30Z", "revision": "x"}}"#
userJSON["ai_consents"] = object(Data(mapJSON.utf8))
let withMap = try! JSONSerialization.data(withJSONObject: userJSON)
let meMap = decodeFixture(User.self, "user with ai_consents", from: withMap)
expect(meMap.aiConsents?.count == 3 && meMap.aiConsents?["coach"]?.choice == .granted && meMap.aiConsents?["coach"]?.revision == "Yq3v9TzKmP2w", "user: the coach entry (dictionary keys are not converted)")
expect(meMap.aiConsents?["meal_photo"]?.choice == nil && meMap.aiConsents?["meal_photo"]?.policyVersion == nil && meMap.aiConsents?["meal_photo"]?.decidedAt == nil && meMap.aiConsents?["meal_photo"]?.revision == "Kd82nQp4WxT7", "user: meal_photo never asked: a null choice and a revision")
expect(meMap.aiConsents?["a_later_purpose"]?.choice?.rawValue == "later_choice", "user: an unknown purpose and an unknown choice still decode")

let photoGranted = decodeFixture(AIConsentPurposeState.self, "ai_state_1.json")
expect(photoGranted.choice == .granted && photoGranted.policyVersion == "2027-01-15" && photoGranted.decidedAt != nil && photoGranted.revision == "Rm5xH8cL1vB6", "ai state: meal_photo granted, with the revision after the choice")
let photoNever = decodeFixture(AIConsentPurposeState.self, "ai_state_2.json")
expect(photoNever.choice == nil && photoNever.policyVersion == nil && photoNever.decidedAt == nil && photoNever.revision == "Kd82nQp4WxT7", "ai state: never asked is a null choice with a revision")

// AIConsentPost.purpose: nil omits the key (the server reads that as coach); meal_photo goes out as "meal_photo".
let photoGrantBody = String(data: try! postEncoder.encode(AIConsentPost(choice: .granted, policyVersion: "2027-01-15", appVersion: "1.3.0 (58)", revision: "Kd82nQp4WxT7", purpose: .mealPhoto)), encoding: .utf8)!
expect(photoGrantBody.contains("\"purpose\":\"meal_photo\"") && photoGrantBody.contains("\"revision\":\"Kd82nQp4WxT7\""), "ai consent: a meal_photo granted names its purpose and carries that purpose's revision")
let photoDeclineBody = String(data: try! postEncoder.encode(AIConsentPost(choice: .declined, policyVersion: "2027-01-15", appVersion: "1.3.0 (58)", purpose: .mealPhoto)), encoding: .utf8)!
expect(photoDeclineBody.contains("\"purpose\":\"meal_photo\"") && !photoDeclineBody.contains("revision"), "ai consent: a meal_photo declined names its purpose and omits the revision")
expect(!grantBody.contains("purpose") && !declineBody.contains("purpose"), "ai consent: a coach choice without a purpose omits the key (D372: absent means coach)")

// The five drafts.
let recNames = ["ready", "no food", "failed (timeout)", "expired", "confirmed"]
var drafts: [NutritionRecognitionDraft] = []
for (i, n) in recNames.enumerated() {
    drafts.append(decodeFixture(NutritionRecognitionDraft.self, "recognition_\(i + 1).json"))
    print("✓ NutritionRecognitionDraft ← \(n)")
}
let ready = drafts[0], noFoodDraft = drafts[1], failedDraft = drafts[2], expiredDraft = drafts[3], confirmedDraft = drafts[4]

expect(ready.state == .ready && ready.failureReason == nil && ready.mealId == nil, "ready: no failure reason, no meal")
expect(ready.generatedBy == .ai && ready.model == "claude-haiku-5-5" && ready.generatedAt != nil, "ready: written by AI, Haiku, with a time")
expect(ready.inputMethod == "photo_capture" && ready.mealType == "dinner" && ready.language == "de-DE" && ready.timezone == "Europe/Berlin", "ready: the request's echoes")
expect(ready.expiresAt.timeIntervalSince(ready.createdAt) == 24 * 3600, "ready: expires 24 hours after it was made")
expect(ready.items.count == 3 && ready.clarifications.count == 1, "ready: three items and one clarification")
let apple = ready.items[0], wine = ready.items[1], quark = ready.items[2]
expect(apple.kind == .food && apple.unit == .piece && apple.quantity == 1 && apple.recognitionConfidence == .high && apple.portionConfidence == .medium, "apple: a food, 1 piece, three confidences in words")
expect(apple.candidates.count == 2 && apple.candidates[0].matchConfidence == .high && apple.candidates[0].matchBasis == [.name, .language], "apple: two candidates, the first a high match by name and language")
expect(apple.candidates[0].foodId == UUID(uuidString: "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01") && apple.candidates[0].proposedPortion?.gramWeight == 182 && apple.candidates[0].proposedPortion?.portionId == UUID(uuidString: "a7e40c6e-bfb4-47eb-ad64-aea61136db04"), "apple: the catalog's medium apple, 182 g")
expect(apple.candidates[1].proposedPortion == nil && apple.candidates[1].matchConfidence == .low, "apple: a weaker candidate whose amount cannot be mapped has no proposed portion")
expect(wine.kind == .drink && wine.unit == .glass && wine.candidates.count == 1, "wine: a drink in glasses, matched")
expect(wine.candidates[0].proposedPortion?.unit == "ml" && wine.candidates[0].proposedPortion?.volumeMl == 150 && wine.candidates[0].proposedPortion?.portionId == nil, "wine: the glass is converted to 150 ml, no portion id")
expect(quark.candidates.isEmpty && quark.unit == .tbsp, "quark: unmatched (candidates is []), 2 tbsp")

expect(noFoodDraft.state == .noFood && noFoodDraft.items.isEmpty && noFoodDraft.generatedBy == .ai && noFoodDraft.failureReason == nil, "no food: a model answer was received, so generated_by is ai")
expect(failedDraft.state == .failed && failedDraft.failureReason == .timeout && failedDraft.generatedBy == nil && failedDraft.model == nil && failedDraft.generatedAt == nil, "failed: a timeout has no answer, so no generated_by, model or time")
expect(expiredDraft.state == .expired && expiredDraft.items.isEmpty && expiredDraft.clarifications.isEmpty && expiredDraft.mealId == nil, "expired: a tombstone without items")
expect(confirmedDraft.state == .confirmed && confirmedDraft.mealId == UUID(uuidString: "d4f6a8b0-2c3e-4f50-9a1b-2c3d4e5f6a70") && confirmedDraft.items.isEmpty, "confirmed: a tombstone with the meal")
// A tombstone keeps only id, state, created_at, expires_at and meal_id (D370, security review of D1): the five echoes are nil (optionals in the mirror).
for (n, t) in [("expired", expiredDraft), ("confirmed", confirmedDraft)] {
    expect(t.inputMethod == nil && t.consumedAt == nil && t.timezone == nil && t.mealType == nil && t.language == nil, "\(n): the five request echoes are nil on a tombstone")
    expect(t.generatedBy == nil && t.model == nil && t.generatedAt == nil && t.failureReason == nil, "\(n): generated_by, model, generated_at and failure_reason are nil on a tombstone")
}
for (n, d) in [("ready", ready), ("no food", noFoodDraft), ("failed", failedDraft)] {
    expect(d.inputMethod != nil && d.consumedAt != nil && d.timezone != nil && d.mealType != nil && d.language != nil, "\(n): the five request echoes are non-nil on a live draft")
}
expect(expiredDraft.id == ready.id && confirmedDraft.id == ready.id, "the tombstones are the ready draft's later states")

// The rules the app may rely on, over every example.
let drinkUnits: Set<String> = ["ml", "l", "glass", "cup"]
let tombstones: Set<String> = ["expired", "confirmed", "discarded"]
for (i, d) in drafts.enumerated() {
    let n = recNames[i]
    expect((d.failureReason != nil) == (d.state == .failed), "\(n): failure_reason is non-null exactly when the state is failed")
    expect((d.mealId != nil) == (d.state == .confirmed), "\(n): meal_id is non-null exactly when the state is confirmed")
    expect(d.state == .ready || (d.items.isEmpty && d.clarifications.isEmpty), "\(n): only a ready draft has items and clarifications")
    expect(d.state != .ready || (1...50).contains(d.items.count), "\(n): a ready draft has 1 to 50 items")
    expect(!tombstones.contains(d.state.rawValue) || (d.generatedBy == nil && d.model == nil && d.failureReason == nil && d.generatedAt == nil), "\(n): a tombstone has no generated_by, model, generated_at or failure reason")
    let echoes = [d.inputMethod != nil, d.consumedAt != nil, d.timezone != nil, d.mealType != nil, d.language != nil]
    expect(tombstones.contains(d.state.rawValue) ? echoes.allSatisfy { !$0 } : echoes.allSatisfy { $0 }, "\(n): the five request echoes are nil exactly on a tombstone")
    expect(d.model == nil || d.generatedBy != nil, "\(n): a model only with generated_by")
    expect(d.clarifications.count <= 5 && d.clarifications.allSatisfy { $0.count <= 120 }, "\(n): at most 5 clarifications of at most 120 characters")
    for item in d.items {
        expect(item.label.count <= 80 && !item.label.isEmpty, "\(n)/\(item.label): a label of 1 to 80 characters")
        expect((item.quantity == nil) == (item.unit == nil), "\(n)/\(item.label): quantity and unit are null together")
        if item.kind == .drink, let u = item.unit { expect(drinkUnits.contains(u.rawValue), "\(n)/\(item.label): a drink takes only ml, l, glass or cup") }
        expect(item.assumptions.count <= 5 && item.alternatives.count <= 5 && (item.assumptions + item.alternatives).allSatisfy { $0.count <= 120 }, "\(n)/\(item.label): at most 5 assumptions and 5 alternatives of at most 120 characters")
        expect(item.candidates.count <= 5, "\(n)/\(item.label): at most 5 candidates")
        for c in item.candidates {
            // glass and cup are the model's units for the review screen only: a proposed portion is a catalog selection.
            if let p = c.proposedPortion { expect(["g", "ml", "portion", "serving"].contains(p.unit), "\(n)/\(item.label): a proposed portion is in catalog units") }
        }
    }
}
print("✓ the rules of the five drafts")

// An open enum: a state, a failure reason, a kind, a unit, a confidence and a match basis a later server adds still decode.
var laterDraft = String(data: data("recognition_1.json"), encoding: .utf8)!
laterDraft = laterDraft.replacingOccurrences(of: "\"state\": \"ready\"", with: "\"state\": \"later_state\"")
laterDraft = laterDraft.replacingOccurrences(of: "\"kind\": \"drink\"", with: "\"kind\": \"later_kind\"")
laterDraft = laterDraft.replacingOccurrences(of: "\"unit\": \"glass\"", with: "\"unit\": \"later_unit\"")
laterDraft = laterDraft.replacingOccurrences(of: "\"portion_confidence\": \"low\"", with: "\"portion_confidence\": \"later_confidence\"")
laterDraft = laterDraft.replacingOccurrences(of: "\"match_basis\": [\"name\", \"language\", \"market\"]", with: "\"match_basis\": [\"name\", \"later_basis\"]")
laterDraft = laterDraft.replacingOccurrences(of: "\"generated_by\": \"ai\"", with: "\"generated_by\": \"later_by\"")
let laterD = decodeFixture(NutritionRecognitionDraft.self, "a later draft", from: Data(laterDraft.utf8))
expect(laterD.state.rawValue == "later_state" && laterD.state != .ready && laterD.generatedBy?.rawValue == "later_by", "an unknown state and generated_by keep their raw values")
expect(laterD.items[1].kind.rawValue == "later_kind" && laterD.items[1].unit?.rawValue == "later_unit" && laterD.items[1].portionConfidence.rawValue == "later_confidence", "an unknown kind, unit and confidence keep their raw values")
expect(laterD.items[1].candidates[0].matchBasis.map(\.rawValue) == ["name", "later_basis"], "an unknown match basis keeps its raw value")
let laterFailedJSON = String(data: data("recognition_3.json"), encoding: .utf8)!.replacingOccurrences(of: "\"failure_reason\": \"timeout\"", with: "\"failure_reason\": \"later_reason\"")
let laterFailed = decodeFixture(NutritionRecognitionDraft.self, "a later failure reason", from: Data(laterFailedJSON.utf8))
expect(laterFailed.failureReason?.rawValue == "later_reason" && laterFailed.failureReason != .timeout, "an unknown failure reason keeps its raw value")
print("✓ an unknown state, reason, kind, unit, confidence and match basis still decode")

// The two request bodies: the Swift values encode to the doc's JSON (UUIDs are compared in lower case, as the server writes them;
// a nil optional omits its key, which the server reads as null; the instant is checked apart because its offset is the doc's).
let recEncoder = JSONEncoder()
recEncoder.keyEncodingStrategy = .convertToSnakeCase
recEncoder.dateEncodingStrategy = .iso8601
func canonical(_ any: Any) -> Any {
    if let dict = any as? [String: Any] { return dict.compactMapValues { $0 is NSNull ? nil : canonical($0) } }
    if let list = any as? [Any] { return list.map(canonical) }
    // Only a UUID-shaped string is lower-cased (the server writes UUIDs in lower case, Swift in upper); any other string is compared as it is.
    if let s = any as? String { return UUID(uuidString: s) != nil && s.count == 36 ? s.lowercased() : s }
    return any
}
func object(_ raw: Data) -> [String: Any] { try! JSONSerialization.jsonObject(with: raw) as! [String: Any] }

let post = NutritionRecognitionImagePost(clientRequestId: UUID(uuidString: "2f9c1b7e-6a43-4d58-9e0b-7c1a5d3e8f12")!, inputMethod: .photoCapture,
    consumedAt: Date(timeIntervalSince1970: 1_796_668_200), timezone: "Europe/Berlin", mealType: "dinner", language: "de-DE", market: "DE", aiConsentRevision: "Rm5xH8cL1vB6", image: Data("not a real photo".utf8))
var postSent = object(try! recEncoder.encode(post)), postDoc = object(data("recognition_post.json"))
expect(postSent["consumed_at"] as? String == "2026-12-07T18:30:00Z" && postDoc["consumed_at"] as? String == "2026-12-07T19:30:00+01:00", "image post: the same instant, written with another offset")
postSent["consumed_at"] = nil; postDoc["consumed_at"] = nil
expect(NSDictionary(dictionary: canonical(postSent) as! [String: Any]).isEqual(to: canonical(postDoc) as! [String: Any]), "image post: the Swift body is the doc's body (image as standard base64, the closed input method)")
let postNoMarket = object(try! recEncoder.encode(NutritionRecognitionImagePost(clientRequestId: post.clientRequestId, inputMethod: .photoImport, consumedAt: post.consumedAt, timezone: post.timezone, mealType: "lunch", language: "en", aiConsentRevision: "Rm5xH8cL1vB6", image: Data())))
expect(postNoMarket["market"] == nil && postNoMarket["input_method"] as? String == "photo_import", "image post: a nil market omits the key")

let confirm = NutritionRecognitionConfirm(items: [
    NutritionRecognitionConfirmItem(draftItemId: UUID(uuidString: "b1c2d3e4-f5a6-4b7c-8d9e-0f1a2b3c4d51"), foodId: UUID(uuidString: "0f3c9a52-6a1e-4d0b-9c61-6d3f0a1b2c01")!, quantity: 1, unit: "portion", portionId: UUID(uuidString: "5d0b8c1e-2f47-4a6b-8e13-91c2d4e5f602"), language: "de-DE"),
    NutritionRecognitionConfirmItem(foodId: UUID(uuidString: "9d4e6f80-1b2c-4d3e-8f50-7a8b9c0d1e09")!, quantity: 30, unit: "g", language: "de-DE")], name: "Abendessen")
let confirmSent = object(try! recEncoder.encode(confirm)), confirmDoc = object(data("recognition_confirm.json"))
expect(NSDictionary(dictionary: canonical(confirmSent) as! [String: Any]).isEqual(to: canonical(confirmDoc) as! [String: Any]), "confirm: the Swift body is the doc's body (an added item has no draft_item_id; the doc's null equals the omitted key)")
expect(((confirmSent["items"] as! [[String: Any]])[1])["draft_item_id"] == nil && confirmSent["consumed_at"] == nil, "confirm: nothing optional is sent that the user did not set")
print("✓ NutritionRecognitionImagePost and NutritionRecognitionConfirm encode to the doc's bodies")
print("✓ the AI consent per purpose and meal recognition ← the examples")

let personal = decodeFixture(NutritionRecognitionCandidate.self, "personal_match.json")
expect(personal.matchBasis == [.personal, .name] && personal.matchConfidence == .high &&
       personal.proposedPortion?.quantity == 140, "personal match: saved amount and catalog evidence")

let memoryPatch = UserPatch(recognitionMemory: RecognitionMemoryPatch(enabled: false))
expect(NSDictionary(dictionary: object(try! recEncoder.encode(memoryPatch))).isEqual(to: object(data("memory_patch.json"))),
       "memory patch: the Swift body matches the documented switch")

struct EmptyMealFixture: Decodable {}
let memoryExport = decodeFixture(NutritionMealExportPage<EmptyMealFixture>.self, "memory_export.json")
expect(memoryExport.recognitionMemory?.first?.foodId == personal.foodId &&
       memoryExport.recognitionMemory?.first?.timesChosen == 2, "export: the remembered selection is present")
let contribution = memoryExport.recognitionCorrectionContributions?.first
expect(memoryExport.recognitionCorrectionContributions?.count == 1 &&
       contribution?.weekStart == "2026-12-07" && contribution?.label == personal.foodId.uuidString.lowercased() &&
       contribution?.language == "de-DE" && contribution?.outcome == "food_changed",
       "export: the open-week correction contribution is present")
let corrections = decodeFixture(NutritionRecognitionCorrections.self, "correction_rates.json")
expect(corrections.totals.kept == nil && corrections.totals.removed == nil &&
       corrections.labels.first?.counts.foodChanged == 5, "corrections: disclosed and suppressed counts")
expect(corrections.weeks?.first?.from == "2026-11-30" &&
       corrections.weeks?.first?.to == "2026-12-06" &&
       corrections.weeks?.first?.labels.first?.label == "ce4d62a6-0842-4c65-99f6-040cef51dd99" &&
       corrections.weeks?.first?.labels.first?.counts.kept == 12 &&
       corrections.weeks?.first?.labels.first?.counts.amountChanged == nil,
       "corrections: finalized ISO week with public ID and a suppressed cell")
print("✓ recognition memory settings, candidate, export and correction rates")

// Activities (D480/D481) are contract-only. Exercise the actual Swift encoder
// against the full body, including every explicit null on a replacement.
let activityPuts = decodeFixture([ActivityPut].self, "ActivityPut.json")
let activityBodies = try! JSONSerialization.jsonObject(with: data("ActivityPut.json")) as! NSArray
let encodedBodies = try! JSONSerialization.jsonObject(with: recEncoder.encode(activityPuts)) as! NSArray
expect(encodedBodies == activityBodies, "activity replacements preserve values, nulls and key set")
var unknownPauses = activityPuts[0]
unknownPauses.pauses = nil
unknownPauses.rpe = 6.5
let encodedActivity = object(try! recEncoder.encode(unknownPauses))
expect(encodedActivity["pauses"] is NSNull && activityPuts[0].pauses?.isEmpty == true &&
       encodedActivity["rpe"] as? Double == 6.5, "unknown pauses differ from none and fractional effort survives")
let activityRows = decodeFixture([Activity].self, "Activity.json")
expect(activityRows[0].rpe == 6 && activityRows[1].deletedAt != nil && activityRows[1].sport == nil,
       "activity: live row and tombstone")
let activityPauses = decodeFixture([ActivityPause].self, "ActivityPause.json")
expect(activityPauses[0].end.timeIntervalSince(activityPauses[0].start) == 180, "activity: pause interval")
let activityDays = decodeFixture([ActivityDay].self, "ActivityDay.json")
expect(activityDays[0].activeSec == 2400, "activity: local day split")
let activityScores = decodeFixture([ActivityScoring].self, "ActivityScoring.json")
expect(activityScores[0].state == "stored" && activityScores[1].rpeLoad == 293, "activity: scoring state and load")
let activityLinks = decodeFixture([ActivityLink].self, "ActivityLink.json")
expect(activityLinks[0].workoutId == nil && activityLinks[1].workoutId != nil, "activity: workout link")
let activityPages = decodeFixture([ActivityList].self, "ActivityList.json")
expect(activityPages[0].activities.first?.id == activityRows[0].id, "activity: list")
let activityChanges = decodeFixture([ActivityChanges].self, "ActivityChanges.json")
expect(activityChanges[1].activities.first?.deletedAt != nil, "activity: tombstone in changes")
let activityConflicts = decodeFixture([ActivityConflict].self, "ActivityConflict.json")
expect(activityConflicts[0].current != nil && activityConflicts[1].current == nil, "activity: conflict with and without a row")
let activityGone = decodeFixture([ActivityGone].self, "ActivityGone.json")
expect(activityGone.allSatisfy { $0.code == "activity_deleted" }, "activity: gone")
print("✓ activity replacements, responses and change feed")
