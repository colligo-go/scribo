PRAGMA foreign_keys=OFF;
BEGIN TRANSACTION;
CREATE TABLE tool_runs (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    contract_version INTEGER NOT NULL,
    tool             TEXT NOT NULL CHECK (tool IN ('colligo','scribo')),
    tool_version     TEXT NOT NULL,
    git_sha          TEXT NOT NULL,
    go_version       TEXT NOT NULL,
    host             TEXT,
    step             TEXT,
    config_hash      TEXT,
    argv_shape       TEXT NOT NULL,
    started_at       TEXT NOT NULL,
    ended_at         TEXT,
    exit_code        INTEGER
) STRICT;
INSERT INTO tool_runs VALUES(1,3,'colligo','dev','unknown','go1.26.12','contract-fixture','fetch',NULL,'fetch <accession>','2026-12-23T20:45:51.481Z','2026-12-23T20:45:51.519Z',0);
INSERT INTO tool_runs VALUES(2,3,'colligo','dev','unknown','go1.26.12','contract-fixture','verify',NULL,'verify','2026-12-23T20:45:51.523Z','2026-12-23T20:45:51.535Z',0);
CREATE TABLE schema_migrations (
    version    INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL
) STRICT;
INSERT INTO schema_migrations VALUES(1,'2026-12-23T20:45:51.480Z');
CREATE TABLE study_meta (
    key        TEXT PRIMARY KEY,
    value      BLOB NOT NULL,
    updated_at TEXT NOT NULL
) STRICT;
INSERT INTO study_meta VALUES('study_id',x'74657374','2026-12-23T20:45:51.481Z');
INSERT INTO study_meta VALUES('classification',x'7075626c6963','2026-12-23T20:45:51.481Z');
INSERT INTO study_meta VALUES('created_at',x'323032362d31322d32335432303a34353a35312e3438315a','2026-12-23T20:45:51.481Z');
CREATE TABLE sources (
    id             TEXT PRIMARY KEY,
    classification TEXT NOT NULL CHECK (classification IN ('public','restricted')),
    declared_at    TEXT NOT NULL
) STRICT;
INSERT INTO sources VALUES('ena','public','2026-12-23T20:45:51.482Z');
CREATE TABLE experiments (
    id                  TEXT PRIMARY KEY,
    source              TEXT NOT NULL REFERENCES sources(id),
    type                TEXT NOT NULL,
    condition           TEXT,
    organism            TEXT,
    declared_at         TEXT NOT NULL,
    fetched_at          TEXT,
    expected_file_count INTEGER,
    expected_set_hash   TEXT,
    status              TEXT NOT NULL DEFAULT 'pending'
) STRICT;
INSERT INTO experiments VALUES('PRJEB0001','ena','unknown',NULL,NULL,'2026-12-23T20:45:51.487Z','2026-12-23T20:45:51.487Z',4,'0ddd017027833bb4b78f128fafb2e87d82bbbb483a57c2c840f6795b83242ed6','pending');
CREATE TABLE samples (
    id                 TEXT PRIMARY KEY,
    experiment_id      TEXT NOT NULL REFERENCES experiments(id),
    accession          TEXT NOT NULL,
    role               TEXT NOT NULL,
    replicate          TEXT,
    paired             INTEGER,
    confidence         TEXT NOT NULL,
    source_status      TEXT,
    source_checked_at  TEXT,
    UNIQUE(experiment_id, accession)
) STRICT;
INSERT INTO samples VALUES('f4cab35ccc55bec4c9d1606a9ea71d76','PRJEB0001','SRR0000001','run',NULL,1,'declared','public','2026-12-23T20:45:51.488Z');
INSERT INTO samples VALUES('401001d2dc26449c51c603c25f864482','PRJEB0001','SRR0000002','run',NULL,0,'declared','public','2026-12-23T20:45:51.489Z');
INSERT INTO samples VALUES('e91e349c333941b7cbd2b3226cd55f53','PRJEB0001','SRR0000003','run',NULL,0,'declared','public','2026-12-23T20:45:51.490Z');
CREATE TABLE files (
    id                 TEXT PRIMARY KEY,
    sample_id          TEXT NOT NULL REFERENCES samples(id),
    origin             TEXT NOT NULL CHECK (origin IN ('fetched','adopted')),
    url                TEXT,
    url_query_stripped INTEGER NOT NULL DEFAULT 0,
    path               TEXT,
    path_part          TEXT,
    format             TEXT,
    format_confidence  TEXT,
    size_expected      INTEGER,
    md5_expected       TEXT,
    sha256_expected    TEXT,
    reads_expected     INTEGER,
    bases_expected     INTEGER,
    blake3_root        TEXT,
    outboard_path      TEXT,
    etag               TEXT,
    last_modified      TEXT,
    pair_id            TEXT,
    supersedes         TEXT REFERENCES files(id),
    status             TEXT NOT NULL DEFAULT 'pending',
    attempts           INTEGER NOT NULL DEFAULT 0,
    last_verified_at   TEXT,
    verified_size      INTEGER,
    verified_mtime     TEXT,
    verified_inode     INTEGER,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL,
    UNIQUE(sample_id, url, supersedes)
) STRICT;
INSERT INTO files VALUES('5164d9edbe79cc46f30ec7626dbacffd','f4cab35ccc55bec4c9d1606a9ea71d76','fetched','https://ftp.sra.ebi.ac.uk/vol1/fastq/SRR000/SRR0000001/SRR0000001_1.fastq.gz',0,'ena/PRJEB0001/SRR0000001_1.fastq.gz','ena/PRJEB0001/SRR0000001_1.fastq.gz.part','fastq','declared',221,'e0d6562b4904a3a3ea919d5d0d99f775',NULL,NULL,NULL,'3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11',NULL,'"dd-1"',NULL,'SRR0000001',NULL,'done',0,'2026-12-23T20:45:51.529Z',221,'2026-12-23T20:45:51.498826875Z',454916,'2026-12-23T20:45:51.488Z','2026-12-23T20:45:51.529Z');
INSERT INTO files VALUES('cb06bc980b184d8ddc8ea2db02a57f5d','f4cab35ccc55bec4c9d1606a9ea71d76','fetched','https://ftp.sra.ebi.ac.uk/vol1/fastq/SRR000/SRR0000001/SRR0000001_2.fastq.gz',0,'ena/PRJEB0001/SRR0000001_2.fastq.gz','ena/PRJEB0001/SRR0000001_2.fastq.gz.part','fastq','declared',221,'cf7a8b266d7ee32db81b4e8ea3ef2399',NULL,NULL,NULL,'54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948',NULL,'"dd-2"',NULL,'SRR0000001',NULL,'done',0,'2026-12-23T20:45:51.527Z',221,'2026-12-23T20:45:51.495826862Z',454915,'2026-12-23T20:45:51.489Z','2026-12-23T20:45:51.527Z');
INSERT INTO files VALUES('7fbf422ec793170d6e887a46dc856c43','401001d2dc26449c51c603c25f864482','fetched','https://ftp.sra.ebi.ac.uk/vol1/fastq/SRR000/SRR0000002/SRR0000002.fastq.gz',0,'ena/PRJEB0001/SRR0000002.fastq.gz','ena/PRJEB0001/SRR0000002.fastq.gz.part','fastq','declared',184,'aa3a5a739624256b8d58bc1ea63532d7',NULL,NULL,NULL,'80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d',NULL,'"b8-1"',NULL,NULL,NULL,'done',0,'2026-12-23T20:45:51.534Z',184,'2026-12-23T20:45:51.506826907Z',454917,'2026-12-23T20:45:51.490Z','2026-12-23T20:45:51.534Z');
INSERT INTO files VALUES('02efa997d8865657e78d3005a20ecff5','e91e349c333941b7cbd2b3226cd55f53','fetched','https://ftp.sra.ebi.ac.uk/vol1/fastq/SRR000/SRR0000003/SRR0000003.fastq.gz',0,'ena/PRJEB0001/SRR0000003.fastq.gz','ena/PRJEB0001/SRR0000003.fastq.gz.part','fastq','declared',145,'98ce9c43c3196f08b96bc1905f8ba7d3',NULL,NULL,NULL,'ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c',NULL,'"91-1"',NULL,NULL,NULL,'done',0,'2026-12-23T20:45:51.534Z',145,'2026-12-23T20:45:51.510826923Z',454918,'2026-12-23T20:45:51.491Z','2026-12-23T20:45:51.534Z');
CREATE TABLE file_groups (
    file_id     TEXT NOT NULL REFERENCES files(id),
    idx         INTEGER NOT NULL,
    byte_offset INTEGER NOT NULL,
    size        INTEGER NOT NULL,
    cv          TEXT,
    state       TEXT NOT NULL DEFAULT 'pending',
    PRIMARY KEY (file_id, idx)
) STRICT;
INSERT INTO file_groups VALUES('cb06bc980b184d8ddc8ea2db02a57f5d',0,0,221,'54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','verified');
INSERT INTO file_groups VALUES('5164d9edbe79cc46f30ec7626dbacffd',0,0,221,'3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','verified');
INSERT INTO file_groups VALUES('7fbf422ec793170d6e887a46dc856c43',0,0,184,'80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','verified');
INSERT INTO file_groups VALUES('02efa997d8865657e78d3005a20ecff5',0,0,145,'ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','verified');
CREATE TABLE facts (
    root              TEXT NOT NULL,
    kind              TEXT NOT NULL,
    extractor_version TEXT NOT NULL,
    value             BLOB NOT NULL,
    extracted_at      TEXT NOT NULL,
    run_id            INTEGER REFERENCES tool_runs(id),
    PRIMARY KEY (root, kind, extractor_version)
) STRICT;
INSERT INTO facts VALUES('3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','digests','digests-1',x'7b226d6435223a226530643635363262343930346133613365613931396435643064393966373735222c22736861323536223a2263386565363335376532643064613264656330333637306631663432666639616666353339383665396132656363636236636138383661343466383635616135222c2273697a65223a3232317d','2026-12-23T20:45:51.516Z',1);
INSERT INTO facts VALUES('3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','read_ends','fastq-5',x'7b226669727374223a22535252303030303030312e31222c226c617374223a22535252303030303030312e3430227d','2026-12-23T20:45:51.516Z',1);
INSERT INTO facts VALUES('3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','read_order','fastq-5',x'7b22626c616b6533223a2238386130656334623436366333383432663932623635366439666333313834366332343466303333396435363361383139613531656261643366373838313063227d','2026-12-23T20:45:51.516Z',1);
INSERT INTO facts VALUES('3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','records','fastq-5',x'7b227265636f726473223a34302c226261736573223a323030302c226c656e6774685f686973746f6772616d223a7b223530223a34307d2c226c656e6774685f6f766572666c6f77223a307d','2026-12-23T20:45:51.516Z',1);
INSERT INTO facts VALUES('3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','structure','fastq-5',x'7b22666f726d6174223a226661737471222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a307d','2026-12-23T20:45:51.516Z',1);
INSERT INTO facts VALUES('3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11','structure','gzip-1',x'7b22666f726d6174223a22677a6970222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a302c22756e636f6d707265737365645f6279746573223a343934327d','2026-12-23T20:45:51.516Z',1);
INSERT INTO facts VALUES('54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','digests','digests-1',x'7b226d6435223a226366376138623236366437656533326462383162346538656133656632333939222c22736861323536223a2232363132643431666266306631326261333635333539316437326663313738336438323937303735363932313839303831623363326465386461323064623236222c2273697a65223a3232317d','2026-12-23T20:45:51.517Z',1);
INSERT INTO facts VALUES('54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','read_ends','fastq-5',x'7b226669727374223a22535252303030303030312e31222c226c617374223a22535252303030303030312e3430227d','2026-12-23T20:45:51.517Z',1);
INSERT INTO facts VALUES('54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','read_order','fastq-5',x'7b22626c616b6533223a2238386130656334623436366333383432663932623635366439666333313834366332343466303333396435363361383139613531656261643366373838313063227d','2026-12-23T20:45:51.517Z',1);
INSERT INTO facts VALUES('54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','records','fastq-5',x'7b227265636f726473223a34302c226261736573223a323030302c226c656e6774685f686973746f6772616d223a7b223530223a34307d2c226c656e6774685f6f766572666c6f77223a307d','2026-12-23T20:45:51.517Z',1);
INSERT INTO facts VALUES('54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','structure','fastq-5',x'7b22666f726d6174223a226661737471222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a307d','2026-12-23T20:45:51.517Z',1);
INSERT INTO facts VALUES('54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948','structure','gzip-1',x'7b22666f726d6174223a22677a6970222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a302c22756e636f6d707265737365645f6279746573223a343934327d','2026-12-23T20:45:51.517Z',1);
INSERT INTO facts VALUES('80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','digests','digests-1',x'7b226d6435223a226161336135613733393632343235366238643538626331656136333533326437222c22736861323536223a2232323165353438373538666434333533626261613338326163323139363665356435313633333464643365646439353637626162333462326239623563326635222c2273697a65223a3138347d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','read_ends','fastq-5',x'7b226669727374223a22535252303030303030322e31222c226c617374223a22535252303030303030322e3330227d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','read_order','fastq-5',x'7b22626c616b6533223a2232313762373336333536656132623439313561373737306466623137653764653162343233393238323861366232616662616666313962373564326434376634227d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','records','fastq-5',x'7b227265636f726473223a33302c226261736573223a323130302c226c656e6774685f686973746f6772616d223a7b223730223a33307d2c226c656e6774685f6f766572666c6f77223a307d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','structure','fastq-5',x'7b22666f726d6174223a226661737471222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a307d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d','structure','gzip-1',x'7b22666f726d6174223a22677a6970222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a302c22756e636f6d707265737365645f6279746573223a343930327d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','digests','digests-1',x'7b226d6435223a223938636539633433633331393666303862393662633139303566386261376433222c22736861323536223a2266666664613438336136303336323438356638336665306338383939633466356631623762383938623965356436653866386533373730303336346161363265222c2273697a65223a3134357d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','read_ends','fastq-5',x'7b226669727374223a22535252303030303030332e31222c226c617374223a22535252303030303030332e3230227d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','read_order','fastq-5',x'7b22626c616b6533223a2231393631376261343938613564653731316136633731633439353332383163313839623566333866663134353431623934343435613339353539383835336236227d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','records','fastq-5',x'7b227265636f726473223a32302c226261736573223a313230302c226c656e6774685f686973746f6772616d223a7b223630223a32307d2c226c656e6774685f6f766572666c6f77223a307d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','structure','fastq-5',x'7b22666f726d6174223a226661737471222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a307d','2026-12-23T20:45:51.518Z',1);
INSERT INTO facts VALUES('ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c','structure','gzip-1',x'7b22666f726d6174223a22677a6970222c2276616c6964223a747275652c22726561736f6e223a22222c226f6666736574223a302c22756e636f6d707265737365645f6279746573223a323836327d','2026-12-23T20:45:51.518Z',1);
CREATE TABLE file_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      INTEGER NOT NULL REFERENCES tool_runs(id),
    file_id     TEXT NOT NULL REFERENCES files(id),
    from_status TEXT,
    to_status   TEXT NOT NULL,
    reason      TEXT,
    occurred_at TEXT NOT NULL
) STRICT;
INSERT INTO file_events VALUES(1,1,'5164d9edbe79cc46f30ec7626dbacffd',NULL,'pending','declared by the source','2026-12-23T20:45:51.488Z');
INSERT INTO file_events VALUES(2,1,'cb06bc980b184d8ddc8ea2db02a57f5d',NULL,'pending','declared by the source','2026-12-23T20:45:51.489Z');
INSERT INTO file_events VALUES(3,1,'7fbf422ec793170d6e887a46dc856c43',NULL,'pending','declared by the source','2026-12-23T20:45:51.490Z');
INSERT INTO file_events VALUES(4,1,'02efa997d8865657e78d3005a20ecff5',NULL,'pending','declared by the source','2026-12-23T20:45:51.491Z');
INSERT INTO file_events VALUES(5,1,'cb06bc980b184d8ddc8ea2db02a57f5d','pending','queued',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(6,1,'cb06bc980b184d8ddc8ea2db02a57f5d','queued','downloading',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(7,1,'5164d9edbe79cc46f30ec7626dbacffd','pending','queued',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(8,1,'5164d9edbe79cc46f30ec7626dbacffd','queued','downloading',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(9,1,'cb06bc980b184d8ddc8ea2db02a57f5d','downloading','verifying',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(10,1,'cb06bc980b184d8ddc8ea2db02a57f5d','verifying','validating',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(11,1,'5164d9edbe79cc46f30ec7626dbacffd','downloading','verifying',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(12,1,'cb06bc980b184d8ddc8ea2db02a57f5d','validating','done',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(13,1,'5164d9edbe79cc46f30ec7626dbacffd','verifying','validating',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(14,1,'7fbf422ec793170d6e887a46dc856c43','pending','queued',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(15,1,'5164d9edbe79cc46f30ec7626dbacffd','validating','done',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(16,1,'7fbf422ec793170d6e887a46dc856c43','queued','downloading',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(17,1,'02efa997d8865657e78d3005a20ecff5','pending','queued',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(18,1,'02efa997d8865657e78d3005a20ecff5','queued','downloading',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(19,1,'7fbf422ec793170d6e887a46dc856c43','downloading','verifying',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(20,1,'7fbf422ec793170d6e887a46dc856c43','verifying','validating',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(21,1,'7fbf422ec793170d6e887a46dc856c43','validating','done',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(22,1,'02efa997d8865657e78d3005a20ecff5','downloading','verifying',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(23,1,'02efa997d8865657e78d3005a20ecff5','verifying','validating',NULL,'2026-12-23T20:45:51Z');
INSERT INTO file_events VALUES(24,1,'02efa997d8865657e78d3005a20ecff5','validating','done',NULL,'2026-12-23T20:45:51Z');
CREATE TABLE raw_responses (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id        INTEGER NOT NULL REFERENCES tool_runs(id),
    source        TEXT NOT NULL REFERENCES sources(id),
    endpoint      TEXT NOT NULL,
    accession     TEXT NOT NULL,
    body          BLOB,
    body_encoding TEXT NOT NULL CHECK (body_encoding IN ('zstd','none','hash_only')),
    body_hash     TEXT NOT NULL,
    body_size     INTEGER NOT NULL,
    fetched_at    TEXT NOT NULL
) STRICT;
INSERT INTO raw_responses VALUES(1,1,'ena','https://www.ebi.ac.uk/ena/portal/api/filereport','PRJEB0001',x'28b52ffd44006101b50800c25238205069eb00b4e573582cb7afdd25cd3fd02b509773c2545ba24cae6766e68b3e35bc8a58555aed97f8b3a8505bf7ab3d4371b56dd7c935e858ebee6545ad89ad268f5bf572b8ee997aec97e2c4ab75e2cadb9d11040305890365b730ff3014219414255de6c3326b6bcd11b64306d32ffbc70d61f2d6e2679e44775049125b7be8a9d7b6396c6f4fa8a5e7a5d64350f9d080701cab2008b24cc380243c87f3637978b8230fc68c2a805024020c7491427100209fe95342e9af73f1344e790e1d9570365e3d05c68ccac2941e753e4dc319a5e1b8f30ba38b6691123ae7cae27102140002bb802d603bc1c9c4b0a4316316d8c46038c31b78401347c2214889713190d53ea9c3908623b836bbb8dbe29ceb163255eca8ee','zstd','83697404d7c49213527a95dea66366e6933e01ebedca64d9289b582cae33db85',609,'2026-12-23T20:45:51.482Z');
CREATE TABLE discrepancies (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id        INTEGER NOT NULL REFERENCES tool_runs(id),
    experiment_id TEXT REFERENCES experiments(id),
    file_id       TEXT REFERENCES files(id),
    field         TEXT NOT NULL,
    declared      TEXT,
    observed      TEXT,
    severity      TEXT NOT NULL CHECK (severity IN ('fatal','blocking','advisory')),
    resolved      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT NOT NULL
) STRICT;
CREATE TABLE reference_assets (
    id                 TEXT PRIMARY KEY,
    experiment_id      TEXT NOT NULL REFERENCES experiments(id),
    asset_kind         TEXT NOT NULL CHECK (asset_kind IN ('fasta','transcripts','gtf','gff3','blacklist','proteome')),
    assembly           TEXT NOT NULL,
    release            TEXT,
    release_confidence TEXT NOT NULL,
    chromosome_naming  TEXT,
    seqcol_digest      TEXT,
    coord_digest       TEXT,
    file_id            TEXT NOT NULL REFERENCES files(id)
) STRICT;
CREATE TABLE experiment_references (
    experiment_id TEXT NOT NULL REFERENCES experiments(id),
    asset_id      TEXT NOT NULL REFERENCES reference_assets(id),
    PRIMARY KEY (experiment_id, asset_id)
) STRICT;
CREATE TABLE derived_files (
    id               TEXT PRIMARY KEY,
    path             TEXT NOT NULL,
    format           TEXT,
    blake3_root      TEXT,
    classification   TEXT NOT NULL,
    builder          TEXT NOT NULL,
    builder_version  TEXT NOT NULL,
    params_hash      TEXT NOT NULL,
    built_at         TEXT NOT NULL,
    run_id           INTEGER NOT NULL REFERENCES tool_runs(id)
) STRICT;
CREATE TABLE derived_parents (
    derived_id  TEXT NOT NULL REFERENCES derived_files(id),
    parent_kind TEXT NOT NULL CHECK (parent_kind IN ('file','derived')),
    parent_id   TEXT NOT NULL,
    PRIMARY KEY (derived_id, parent_kind, parent_id)
) STRICT;
CREATE TABLE chipseq_samples (
    sample_id       TEXT PRIMARY KEY REFERENCES samples(id),
    target          TEXT,
    input_sample_id TEXT REFERENCES samples(id),
    antibody        TEXT
) STRICT;
CREATE TABLE rnaseq_samples (
    sample_id    TEXT PRIMARY KEY REFERENCES samples(id),
    treatment    TEXT,
    strandedness TEXT,
    time_point   TEXT
) STRICT;
CREATE TABLE singlecell_samples (
    sample_id    TEXT PRIMARY KEY REFERENCES samples(id),
    library_type TEXT,
    chemistry    TEXT,
    barcode_read TEXT
) STRICT;
CREATE TABLE tabular_samples (
    sample_id   TEXT PRIMARY KEY REFERENCES samples(id),
    kind        TEXT,
    row_count   INTEGER,
    column_hash TEXT
) STRICT;
PRAGMA writable_schema=ON;
CREATE TABLE IF NOT EXISTS sqlite_sequence(name,seq);
DELETE FROM sqlite_sequence;
INSERT INTO sqlite_sequence VALUES('tool_runs',2);
INSERT INTO sqlite_sequence VALUES('raw_responses',1);
INSERT INTO sqlite_sequence VALUES('file_events',24);
CREATE INDEX idx_files_status        ON files(status);
CREATE INDEX idx_files_sample_id     ON files(sample_id);
CREATE INDEX idx_files_verified      ON files(last_verified_at);
CREATE INDEX idx_files_pair          ON files(pair_id);
CREATE INDEX idx_groups_file         ON file_groups(file_id, state);
CREATE INDEX idx_files_root          ON files(blake3_root);
CREATE INDEX idx_samples_exp_id      ON samples(experiment_id);
CREATE INDEX idx_samples_role        ON samples(role, experiment_id);
CREATE INDEX idx_raw_responses_acc   ON raw_responses(accession, source);
CREATE INDEX idx_discrepancies_open  ON discrepancies(resolved, severity);
CREATE INDEX idx_events_file         ON file_events(file_id, occurred_at);
CREATE INDEX idx_events_run          ON file_events(run_id);
CREATE INDEX idx_derived_parents_rev ON derived_parents(parent_id);
CREATE UNIQUE INDEX idx_files_path_unique ON files(path) WHERE path IS NOT NULL;
CREATE UNIQUE INDEX idx_files_part_unique ON files(path_part) WHERE path_part IS NOT NULL;
PRAGMA writable_schema=OFF;
COMMIT;
