-- Migration: Create read-only views for the AI assistant
-- Description: The AI service (gatra-budget-ai) lets admins ask ad-hoc questions
-- that it answers with SQL. That SQL runs as the role gatra_agent_ro, which may
-- read only the curated views in schema ai_ro below, never the tables
-- themselves. The views run with their owner's privileges, so the role needs no
-- grant on the base tables.
--
-- Rules for these views:
-- - Leave out anything sensitive: users, addresses, passwords, created_by
--   (holds user identities) and client contact details.
-- - A new or changed view is a new migration, followed by the guarded GRANT
--   block at the end of this file.
--
-- The role itself is created by gatra-budget-ai/scripts/setup_ai_db.sql (run
-- once by a superuser, it also sets the password). The GRANT below is skipped
-- while the role does not exist yet; the setup script grants it then.

CREATE SCHEMA IF NOT EXISTS ai_ro;

COMMENT ON SCHEMA ai_ro IS 'Read-only views for the AI assistant SQL tool (role gatra_agent_ro)';

CREATE OR REPLACE VIEW ai_ro.project_groups AS
SELECT g.id, g.nama, g.deskripsi
FROM project_groups g;

CREATE OR REPLACE VIEW ai_ro.clients AS
SELECT c.id, c.name
FROM clients c;

CREATE OR REPLACE VIEW ai_ro.contract_types AS
SELECT ct.id, ct.name, ct.code
FROM contract_types ct;

CREATE OR REPLACE VIEW ai_ro.cost_types AS
SELECT ct.id, ct.nama_biaya, ct.kode
FROM cost_types ct;

CREATE OR REPLACE VIEW ai_ro.operational_cost_types AS
SELECT oct.id, oct.nama_biaya
FROM operational_cost_types oct;

CREATE OR REPLACE VIEW ai_ro.deduction_types AS
SELECT dt.id, dt.nama
FROM deduction_types dt;

CREATE OR REPLACE VIEW ai_ro.projects AS
SELECT
    p.id,
    p.no_sp2k,
    p.no_perjanjian,
    p.no_amandemen,
    p.tanggal_perjanjian,
    p.judul_pekerjaan,
    p.tanggal_mulai,
    p.tanggal_selesai,
    p.nilai_pekerjaan,
    p.client_id,
    c.name AS client_name,
    p.contract_type_id,
    ct.name AS contract_type_name,
    p.project_group_id,
    g.nama AS project_group_nama,
    p.created_at
FROM projects p
LEFT JOIN clients c ON c.id = p.client_id
LEFT JOIN contract_types ct ON ct.id = p.contract_type_id
LEFT JOIN project_groups g ON g.id = p.project_group_id;

CREATE OR REPLACE VIEW ai_ro.transactions AS
SELECT
    t.id,
    t.project_id,
    p.no_sp2k,
    p.judul_pekerjaan,
    p.project_group_id,
    t.cost_type_id,
    ct.nama_biaya AS cost_type_nama,
    t.tanggal_transaksi,
    t.bulan_realisasi,
    t.deskripsi_realisasi,
    t.jumlah_realisasi,
    t.jumlah_tenaga_kerja
FROM transactions t
JOIN projects p ON p.id = t.project_id
LEFT JOIN cost_types ct ON ct.id = t.cost_type_id;

CREATE OR REPLACE VIEW ai_ro.cost_operations AS
SELECT
    co.id,
    co.operational_cost_type_id,
    oct.nama_biaya AS operational_cost_type_nama,
    co.tanggal_transaksi,
    co.bulan_realisasi,
    co.deskripsi,
    co.jumlah
FROM cost_operations co
LEFT JOIN operational_cost_types oct ON oct.id = co.operational_cost_type_id;

CREATE OR REPLACE VIEW ai_ro.invoices AS
SELECT
    i.id,
    i.no_invoice,
    i.project_id,
    p.no_sp2k,
    p.judul_pekerjaan,
    p.project_group_id,
    i.nama_invoice,
    i.tgl_tagihan,
    i.tgl_bayar,
    i.status,
    i.metode_pembayaran,
    i.periode_tagihan,
    i.nilai,
    i.nilai_penerimaan,
    CASE WHEN i.status = 'Kliring' THEN i.nilai - i.nilai_penerimaan END AS potongan,
    i.manajemen_fee,
    i.description
FROM invoices i
JOIN projects p ON p.id = i.project_id;

CREATE OR REPLACE VIEW ai_ro.invoice_deductions AS
SELECT
    d.id,
    d.invoice_id,
    i.no_invoice,
    d.deduction_type_id,
    dt.nama AS deduction_type_nama,
    d.jumlah,
    d.keterangan
FROM invoice_deductions d
JOIN invoices i ON i.id = d.invoice_id
LEFT JOIN deduction_types dt ON dt.id = d.deduction_type_id;

COMMENT ON VIEW ai_ro.invoices IS 'Invoices with their project; potongan = nilai - nilai_penerimaan for Kliring invoices, NULL while Submit';

-- Grant read access when the role already exists (the setup script creates it).
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gatra_agent_ro') THEN
        EXECUTE 'GRANT USAGE ON SCHEMA ai_ro TO gatra_agent_ro';
        EXECUTE 'GRANT SELECT ON ALL TABLES IN SCHEMA ai_ro TO gatra_agent_ro';
    END IF;
END
$$;

-- DOWN
-- DROP SCHEMA IF EXISTS ai_ro CASCADE;
