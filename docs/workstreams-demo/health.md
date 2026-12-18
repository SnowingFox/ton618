If the database ping fails, `GET /api/health` still returns HTTP 200 but reports `"status": "degraded"` and `"ok": false`.
