-- Read inputs shared with the API. Notification production does not write scores or Nutrition data.
GRANT SELECT (birth_year, sleep_base_min, max_hr) ON public.users TO ryft_notify;
GRANT SELECT (id,user_id,kind,policy_version,granted_at,revoked_at) ON public.consents TO ryft_notify;
GRANT SELECT ON public.feature_flags TO ryft_notify, ryft_scoring;
GRANT SELECT (user_id,status,from_date,until_date,updated_at) ON public.athlete_status_periods TO ryft_notify;
GRANT SELECT (user_id,wake_date,recovery_score,acute_drop,drop_reason,confounders,soreness) ON public.recovery_checkins TO ryft_notify;
GRANT SELECT (user_id,stage,end_at) ON public.sleep_segments TO ryft_notify;
GRANT SELECT (id,value,unit) ON public.samples TO ryft_notify;
GRANT SELECT (user_id,workout_id,session_rpe) ON public.workout_ratings TO ryft_notify;
GRANT SELECT (user_id,id,activity,start_at,end_at,avg_hr,max_hr,energy_kcal,distance_m,source,strain,
    strain_measured,muscular_load,session_id,model_version,duplicate_of,trimp,
    coaching_source_bundle_id,coaching_user_entered,coaching_tz_offset_sec) ON public.workouts TO ryft_notify;
GRANT SELECT (strain,baseline_days,baseline_hrv_days,baseline_rhr_days,calibrating,calibrating_reason,
    sleep_has_stages,hrv_ms,details,rhr,hrv_metric,model_version,resp_rate,sleep_need_min,sleep_actual_min,nap_min,
    sleep_start,sleep_end,in_bed_min,steps,active_kcal,resting_kcal,trimp,hr_min,muscular_trimp,hr_workouts)
    ON public.daily_scores TO ryft_notify;

CREATE POLICY coach_notify_consents ON public.consents FOR SELECT TO ryft_notify USING (true);
CREATE POLICY coach_flag_read ON public.feature_flags FOR SELECT TO ryft_notify,ryft_scoring USING (true);
CREATE POLICY coach_notify_status ON public.athlete_status_periods FOR SELECT TO ryft_notify USING (true);
CREATE POLICY coach_notify_checkins ON public.recovery_checkins FOR SELECT TO ryft_notify USING (true);
CREATE POLICY coach_notify_sleep ON public.sleep_segments FOR SELECT TO ryft_notify USING (true);
CREATE POLICY coach_notify_ratings ON public.workout_ratings FOR SELECT TO ryft_notify USING (true);
CREATE POLICY coach_notify_workouts ON public.workouts FOR SELECT TO ryft_notify USING (true);

GRANT USAGE ON SCHEMA nutrition TO ryft_notify;
GRANT EXECUTE ON FUNCTION nutrition.account() TO ryft_notify;
GRANT SELECT (user_id,body_mass_kg,sweat_rate_l_per_h,sweat_na_mg_per_l,sex) ON nutrition.n2r_profiles TO ryft_notify;
GRANT SELECT (user_id,settings,active_from,switched_on,gme,tissue_density,sweat_rate_lph,sweat_sodium_mg_l,last_calibrated)
    ON nutrition.user_goal_profiles TO ryft_notify;
GRANT SELECT (user_id,day,data) ON nutrition.coaching_feedback TO ryft_notify;
GRANT SELECT (user_id,day,tdee_kcal,projected_kcal,plan,workout_source,sport,n2r_projection,goal,model_version,captured_at)
    ON nutrition.daily_energy_states TO ryft_notify;
GRANT SELECT (user_id,wake_date,ln_rmssd_7d_cv,ln_rmssd_delta,rhr_delta,swc,n2r_score_breakdown,processed_at)
    ON nutrition.daily_biometric_baselines TO ryft_notify;
GRANT SELECT (user_id,source_provider,external_id,parent_workout_id,was_user_entered,start_at,end_at,tz_offset_sec,
    sport_type,duration_sec,active_kcal_raw,mechanical_work_kj,distance_m,avg_hr,max_hr,normalized_power_w,ftp_w,rr_intervals_available)
    ON nutrition.canonical_workouts TO ryft_notify;
GRANT SELECT (user_id,at_time,mass_kg) ON nutrition.wearable_weights TO ryft_notify;
GRANT SELECT (user_id,wake_at,rmssd_ms,rhr,provider) ON nutrition.wearable_nights TO ryft_notify;
GRANT SELECT (user_id,id,local_date,consumed_at) ON nutrition.meals TO ryft_notify;
GRANT SELECT (user_id,id,meal_id,nutrients) ON nutrition.meal_items TO ryft_notify;

CREATE POLICY coach_notify_n2r_profile ON nutrition.n2r_profiles FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_goal ON nutrition.user_goal_profiles FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_feedback ON nutrition.coaching_feedback FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_energy ON nutrition.daily_energy_states FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_baseline ON nutrition.daily_biometric_baselines FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_canonical ON nutrition.canonical_workouts FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_weights ON nutrition.wearable_weights FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_nights ON nutrition.wearable_nights FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_meals ON nutrition.meals FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
CREATE POLICY coach_notify_items ON nutrition.meal_items FOR SELECT TO ryft_notify USING (user_id = nutrition.account());
