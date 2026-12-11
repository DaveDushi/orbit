-- Postgres: the same change as apps/server/migrations/20261211075705_value_keys_covering_index.sql
-- Fork: upstream 20261209094524_value_keys_covering_index.sql (coollabsio/orbit 227280424/051fba0fa), ported with a fork timestamp.
-- Docs databases at scale (spec 9.20): with statistics the planner reads the rows of a view query from pages and
-- looks up each value by (page_id, property_id). This index holds the keys the SQL engine reads, so the lookup
-- reads no table row.
CREATE INDEX page_property_values_keys ON page_property_values
    (page_id, property_id, num_key, text_key, date_key, date_end_key, date_day);
