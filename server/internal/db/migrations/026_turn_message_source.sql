-- A turn's prompt can come from another agent thread (`galaxia threads tell`), a crew update,
-- an issue comment or a connector instead of the owner. `source` records that origin so the
-- UI can show "from TH-74" instead of drawing the owner's bubble. NULL = the owner typed it.
ALTER TABLE turns ADD COLUMN IF NOT EXISTS source JSONB;
