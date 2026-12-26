BEGIN;
LOCK TABLE dialog IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM dialog WHERE teacher_transfer_off OR teacher_temporary) THEN
 RAISE EXCEPTION 'Cannot remove active chat privacy settings';
 END IF;
END $$;
ALTER TABLE dialog DROP CONSTRAINT teacher_privacy_scope, DROP COLUMN teacher_temporary, DROP COLUMN teacher_transfer_off;
COMMIT;
