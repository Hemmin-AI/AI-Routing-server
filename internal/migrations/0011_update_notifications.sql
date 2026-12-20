-- 11. Update notification and scheduled auto-apply settings
INSERT INTO system_settings (key, value_json) VALUES
    ('update_notify_webhook_url', '""'::jsonb),
    ('update_notify_email_enabled', 'false'::jsonb),
    ('update_auto_apply_enabled', 'false'::jsonb),
    ('update_auto_apply_time', '"03:00"'::jsonb),
    ('update_last_notified_version', '""'::jsonb),
    ('update_last_auto_apply_date', '""'::jsonb)
ON CONFLICT (key) DO NOTHING;
