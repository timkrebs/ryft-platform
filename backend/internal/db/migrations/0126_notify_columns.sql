-- Deploy after all notify revisions use the eligibility-only SessionNotice query.
-- Roll back before routing traffic to older notify code by restoring the SELECT
-- grants from 0015 in a new migration. RLS and the coach producer stay unchanged.
SET LOCAL lock_timeout = '2s';

-- Coach still needs started_at for FirstCompletedSessionStart.
REVOKE SELECT (title, strain, muscular_trimp) ON public.sessions FROM ryft_notify;
REVOKE SELECT (id, name_en, name_de) ON public.exercises FROM ryft_notify;
REVOKE SELECT ON public.personal_records FROM ryft_notify;
GRANT SELECT (user_id, session_id) ON public.personal_records TO ryft_notify;

-- A claim's identity is fixed. Defaults set the initial timestamp and device count.
REVOKE INSERT, UPDATE ON public.notifications_sent FROM ryft_notify;
GRANT INSERT (user_id, day, category), UPDATE (devices, sent_at)
ON public.notifications_sent TO ryft_notify;
