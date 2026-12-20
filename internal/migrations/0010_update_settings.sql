-- 10. Admin-configurable update checker settings
INSERT INTO system_settings (key, value_json) VALUES
    ('update_check_enabled', 'true'::jsonb),
    ('update_check_interval_hours', '24'::jsonb),
    ('update_channel', '"stable"'::jsonb)
ON CONFLICT (key) DO NOTHING;
