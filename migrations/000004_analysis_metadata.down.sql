ALTER TABLE contents
  DROP COLUMN IF EXISTS audio_locale_alternatives,
  DROP COLUMN IF EXISTS audio_is_mixed_language,
  DROP COLUMN IF EXISTS audio_speech_present,
  DROP COLUMN IF EXISTS audio_locale_confidence,
  DROP COLUMN IF EXISTS audio_locale_hint,
  DROP COLUMN IF EXISTS ai_analysis_job_id;
