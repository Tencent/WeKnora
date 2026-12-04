-- Physical attempt evidence must survive application rollback. Disable the
-- application integration before downgrading; do not erase the audit ledger.
SELECT 1;
