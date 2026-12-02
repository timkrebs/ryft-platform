# RFT-141 step 4: the `limited` threshold on the owner's data (scoring-scientist, 2026-12-01)

D334: a counted day is heart-rate covered when `hr_minutes_awake ≥ 300`; heart-zone minutes are `limited` when
`2 · covered < counted`. Production could not be read from the session (the Supabase tool was refused), and no account
has the day keys yet (they are stored only under a consent to 2026-12-01), so the numbers come from raw samples.

## The query (read-only; Supabase SQL editor as `postgres`; replace `<user-id>` with `GET /v1/me` → `id`)

Aggregates only: no per-day row, no bpm. Desk-checked against migrations 0001, 0003, 0008, 0020 and 0064, not run.
Simplifications: the main night is the one stored in `daily_scores`; `DedupSources` is approximated by one source per
UTC hour; every counted day is taken to carry the key; D334's all-zero `missing` rule is left out.

```sql
WITH p AS (SELECT id uid, tz, (now() AT TIME ZONE tz)::date - 1 e FROM users WHERE id = '<user-id>'::uuid),
days AS (SELECT uid, e - k day, k < 90 in90, k / 7 block,
         ((e - k)::timestamp AT TIME ZONE tz) t0, ((e - k + 1)::timestamp AT TIME ZONE tz) t1
         FROM p, generate_series(0, 90) k),
raw AS (SELECT d.day, s.start_at, s.source, date_trunc('hour', s.start_at AT TIME ZONE 'UTC') h
        FROM days d JOIN samples s ON s.user_id = d.uid AND s.type = 'heart_rate'
         AND s.start_at >= d.t0 AND s.start_at < d.t1),
src AS (SELECT day, h, source, row_number() OVER (PARTITION BY day, h ORDER BY count(*) DESC, source COLLATE "C") rk
        FROM raw GROUP BY day, h, source),
pts AS (SELECT r.day, r.start_at, lead(r.start_at) OVER (PARTITION BY r.day ORDER BY r.start_at) nxt
        FROM raw r JOIN src x ON (x.day, x.h, x.source) = (r.day, r.h, r.source) AND x.rk = 1),
night AS (SELECT d.day, d.in90, d.block,
          COALESCE(ds.sleep_start, (ds.details->>'sleep_start')::timestamptz) ss,
          COALESCE(ds.sleep_end, (ds.details->>'sleep_end')::timestamptz) se,
          COALESCE(ds.steps, 0) > 0 AND ((ds.sleep_start IS NOT NULL AND ds.sleep_actual_min > 0)
            OR EXISTS (SELECT 1 FROM recovery_checkins c WHERE c.user_id = d.uid AND c.wake_date = d.day)) complete
          FROM days d LEFT JOIN daily_scores ds ON ds.user_id = d.uid AND ds.day = d.day),
iv AS (SELECT pt.day, pt.nxt - pt.start_at gap FROM pts pt JOIN night n USING (day)
       WHERE pt.nxt > pt.start_at AND (n.ss IS NULL OR pt.start_at < n.ss OR pt.start_at >= n.se)),
pd AS (SELECT n.*, (SELECT count(*) FROM pts WHERE pts.day = n.day) npts,
       COALESCE((SELECT round((extract(epoch FROM sum(least(gap, interval '5 min'))) / 60)::numeric)
                 FROM iv WHERE iv.day = n.day), 0) awake FROM night n),
cnt AS (SELECT * FROM pd WHERE complete AND block IN
        (SELECT block FROM pd WHERE complete GROUP BY block HAVING count(*) >= 2)),
h AS (SELECT * FROM pd WHERE in90 AND npts > 0)
SELECT (SELECT count(*) FROM h) hr_days,
 (SELECT count(*) FILTER (WHERE awake >= 300) FROM h) days_ge_300,
 (SELECT round(avg((awake >= 300)::int), 2) FROM h) share_ge_300,
 (SELECT min(awake) FROM h) mn,
 (SELECT array_agg(round(v::numeric)) FROM (SELECT unnest(percentile_cont(ARRAY[.1,.25,.5,.75,.9]) WITHIN GROUP (ORDER BY awake)) v FROM h) q) p10_25_50_75_90,
 (SELECT max(awake) FROM h) mx,
 (SELECT round(percentile_cont(.5) WITHIN GROUP (ORDER BY extract(epoch FROM gap))::numeric)
    FROM iv JOIN h USING (day)) median_awake_gap_s,
 (SELECT count(*) FROM cnt) counted_91,
 (SELECT count(*) FILTER (WHERE awake >= 300) FROM cnt) covered_91,
 (SELECT 2 * count(*) FILTER (WHERE awake >= 300) < count(*) FROM cnt) limited_91;
```

After the owner's consent to 2026-12-01 and the rescore, the exact numbers are in the stored keys:
`SELECT (details->>'hr_minutes_awake')::int FROM daily_scores WHERE user_id = '<user-id>' AND day >= current_date - 90`
(aggregate it the same way).

## Verdict: keep 300

Apple Watch measures heart rate in the background every few minutes when still (about 4–7 min is the usual
community figure; Apple says only "periodically"; longer under Low Power Mode or a loose fit; uncertain).
- Worn all day with a 1.5 h charging break (≈ 14.5 h): ≈ 870 awake minutes at a 5-min cadence, 435 at 10, 290 at 15.
- Worn only at night: the evening before bedtime and a little after waking, ≈ 60–180.

300 separates the two at any cadence up to about 12 minutes. Change it only if the owner's `median_awake_gap_s` is
above ≈ 600 or his p10 on days worn all day is below 360; then 240 still clears night-only wear. A change moves only
the `limited` label, never a stored number.
