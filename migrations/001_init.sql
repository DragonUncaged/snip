-- Snip URL shortener. Lives in its own schema so it never mixes with other
-- projects sharing the database.
create schema if not exists shortener;

create table if not exists shortener.links (
    id          bigint generated always as identity primary key,
    code        text not null unique,
    is_custom   boolean not null default false,
    target_url  text not null,
    admin_token text not null,
    created_at  timestamptz not null default now(),
    expires_at  timestamptz,
    max_clicks  bigint,
    click_count bigint not null default 0,
    disabled    boolean not null default false
);

-- Click events, range-partitioned by month so old analytics can be dropped
-- (or moved to cold storage) without bloating the hot table.
create table if not exists shortener.link_clicks (
    link_id    bigint not null references shortener.links (id) on delete cascade,
    clicked_at timestamptz not null default now(),
    referrer   text,
    device     text,
    browser    text,
    country    text,
    ip_hash    text
) partition by range (clicked_at);

create index if not exists link_clicks_link_id_at_idx
    on shortener.link_clicks (link_id, clicked_at);

-- Catch-all so a missing monthly partition never loses events.
create table if not exists shortener.link_clicks_default
    partition of shortener.link_clicks default;

-- Creates partitions for the current and next month. The server calls this at
-- startup and once a day, so partitions always exist before rows arrive.
create or replace function shortener.ensure_click_partitions() returns void as $$
declare
    month_start timestamptz;
    part_name   text;
begin
    for i in 0..1 loop
        month_start := date_trunc('month', now()) + make_interval(months => i);
        part_name := 'link_clicks_' || to_char(month_start, 'YYYY_MM');
        execute format(
            'create table if not exists shortener.%I partition of shortener.link_clicks
                 for values from (%L) to (%L)',
            part_name, month_start, month_start + interval '1 month');
    end loop;
end $$ language plpgsql;

select shortener.ensure_click_partitions();

-- The Go server connects as the table owner, which bypasses RLS. Enabling it
-- (with no policies) keeps every other role out, including the public REST roles
-- some hosts add.
alter table shortener.links enable row level security;
alter table shortener.link_clicks enable row level security;
