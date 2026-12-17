-- The concurrency assertion waits until the second transaction is blocked.
GRANT SELECT ON performance_schema.data_lock_waits TO 'brume_parity'@'%';
