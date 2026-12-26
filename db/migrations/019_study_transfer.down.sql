LOCK TABLE dialog_study_transfer IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM dialog_study_transfer) THEN
  RAISE EXCEPTION 'Retained study transfer grants require migration 019';
 END IF;
END $$;
DROP TABLE dialog_study_transfer;
