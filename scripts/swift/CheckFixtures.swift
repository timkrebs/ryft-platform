// Offline: decodes the daily brief's examples of docs/API.md with the Swift mirror and the app's decoder, and asserts the
// facts each example is for. No stack involved. scripts/check_swift.sh extracts the blocks annotated
// `<!-- type: model.CoachBrief -->` (nine, in the order of the doc: build, ease, calibrating, paused, guardrail, no food
// log, not set up, stale, no recovery) and the one annotated `<!-- type: []model.CoachDecision -->` into COACH_FIXTURES, and
// the note's and the AI consent's blocks (D366–D369): four `model.CoachPlus` (ready, pending, unavailable, discarded), one
// `model.CoachNote`, one `[]model.CoachNote`, one `[]model.CoachReason` and one `model.AIConsent`.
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
