UPDATE policy_versions SET global_enabled=true WHERE version=1;
UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key IN ('poll_jobs','normalise_jobs','discover_company');
INSERT INTO policy_tiers(id,axis,name,enabled,version) VALUES('SMOKE_C','company','Smoke company',true,1),('SMOKE_R','role','Smoke role',true,1);
INSERT INTO companies(name,domain,company_tier_id) VALUES('Offline fixture','offline.invalid','SMOKE_C');
INSERT INTO ats_boards(company_id,provider,board_key,state) SELECT id,'greenhouse','greenhouse','verified' FROM companies;
INSERT INTO source_policies(source,poll_allowed) VALUES('boards-api.greenhouse.io',true),('board:greenhouse:greenhouse',true);
INSERT INTO role_families(name,role_tier_id) VALUES('Enterprise Account Manager','SMOKE_R');
INSERT INTO role_families(name,role_tier_id) VALUES('Enterprise Sales Development Representative','SMOKE_R');
INSERT INTO role_families(name,role_tier_id) VALUES('Manager, Enterprise Sales','SMOKE_R');
