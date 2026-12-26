## Garmin for every tester with privacy 2026-12-23 (2026-12-25, D466)

- **PR.** #431 (publication and opening), on #462 (Garmin's own list on main's ConnectGate), on #430 (the text);
  #432 (erasure after a withdrawal, Garmin data included). Not merged: the owner merges.
- **Done.** The owner's approval of the English 2026-12-23 text is recorded (D466); German stays a draft.
  `CONNECT_GARMIN_PREVIEW=off`, push types with dailies and activities, `CONNECT_GARMIN_USER_CAP=100`.
  `check_cloudrun.py` refuses Garmin served with the preview off under a policy that doesn't name Garmin.
  `ConnectGate` names Garmin only by 2026-12-23; the preview keeps working until #431; refresh claims check each
  provider's own list.
- **Open.** Garmin data is still held on main (RFT-110): the other lead's parser and apply PR must merge before
  #431, or testers connect and see nothing. The export of Garmin-delivered data and the attribution field are not
  built yet. `effective` becomes the publication day in the last commit before the merge.
- **Deploy.** The merge of #431 deploys the site and the services (`deploy.yml`, no migration); the steps are in
  #431's body and `docs/OPERATIONS.md` → Going live with privacy 2026-12-23.
