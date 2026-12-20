-- The concurrency assertion waits until the second transaction is blocked.
GRANT SELECT ON performance_schema.data_lock_waits TO 'brume_parity'@'%';

-- Disposable generator fixture. The CLI account can only inspect/read this schema.
CREATE DATABASE brume_inspect;
GRANT CREATE, DROP, INSERT, SELECT ON brume_inspect.* TO 'brume_parity'@'%';
CREATE USER 'brume_inspector'@'%' IDENTIFIED BY 'local-readonly';
GRANT SELECT ON brume_inspect.* TO 'brume_inspector'@'%';
