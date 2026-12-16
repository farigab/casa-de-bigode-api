BEGIN;
INSERT INTO users(id,email,created_at) SELECT gen_random_uuid(),n,now()-interval '1 day' FROM generate_series(1,3) n;
INSERT INTO game_saves(user_id,state) SELECT id,'{"version":11,"coins":30}' FROM users;
INSERT INTO sessions(token_hash,user_id,expires_at,active_at)
SELECT id::text::bytea,id,now()+interval '1 day',now()-CASE WHEN email='1' THEN interval '1 second' ELSE interval '2 minutes' END FROM users;
INSERT INTO sessions(token_hash,user_id,expires_at,active_at) SELECT 'extra',id,now()+interval '1 day',now() FROM users WHERE email='1';
SELECT gift_online('test');
SELECT gift_online('test');
DO $$ BEGIN
 IF (SELECT count(*) FROM coin_gifts) <> 3 OR
    (SELECT count(*) FROM game_saves WHERE state->>'coins'='2030' AND revision=2) <> 3 OR
    (SELECT count(*) FROM game_saves WHERE state->>'coins'='30') <> 0
 THEN RAISE EXCEPTION 'gift failed'; END IF;
END $$;
ROLLBACK;
