-- Migration: Add PPN to invoice clearing
-- Description: A bill below Rp 10.000.000 is paid by the client with 11% PPN
-- included, and Gatra remits that PPN to the tax office itself. nilai_ppn keeps
-- that part apart from nilai_penerimaan, so the balance of a cleared invoice is
-- nilai = nilai_penerimaan + nilai_ppn + SUM(potongan). It is 0 while Submit and
-- for bills of Rp 10.000.000 or more. Existing rows start at 0.

ALTER TABLE invoices ADD COLUMN IF NOT EXISTS nilai_ppn NUMERIC(20,2) NOT NULL DEFAULT 0;

ALTER TABLE invoices DROP CONSTRAINT IF EXISTS invoices_nilai_ppn_valid;
ALTER TABLE invoices ADD CONSTRAINT invoices_nilai_ppn_valid CHECK (
    nilai_ppn >= 0 AND (status = 'Kliring' OR nilai_ppn = 0)
);

COMMENT ON COLUMN invoices.nilai_ppn IS 'PPN included in the payment of a bill below Rp 10.000.000, remitted by Gatra; 0 while Submit';

-- CREATE OR REPLACE VIEW may only append columns, so nilai_ppn comes last.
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
    CASE WHEN i.status = 'Kliring' THEN i.nilai - i.nilai_penerimaan - i.nilai_ppn END AS potongan,
    i.manajemen_fee,
    i.description,
    i.nilai_ppn
FROM invoices i
JOIN projects p ON p.id = i.project_id;

COMMENT ON VIEW ai_ro.invoices IS 'Invoices with their project; potongan = nilai - nilai_penerimaan - nilai_ppn for Kliring invoices, NULL while Submit';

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
-- ALTER TABLE invoices DROP CONSTRAINT IF EXISTS invoices_nilai_ppn_valid;
-- (the view ai_ro.invoices must be dropped and recreated before the column can go)
-- ALTER TABLE invoices DROP COLUMN IF EXISTS nilai_ppn;
