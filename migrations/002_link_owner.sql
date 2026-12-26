-- Links created by a signed-in user belong to that Clerk user ID. Links made
-- without an account keep a null owner and are managed by admin token only.
alter table shortener.links add column if not exists owner_id text;

create index if not exists links_owner_id_created_at_idx
    on shortener.links (owner_id, created_at desc) where owner_id is not null;
