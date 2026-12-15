/** See security-headers.mjs. */
export declare const HSTS: string
export declare const CSP_ENFORCED: string
export declare function cspReportOnly(opts?: { dev?: boolean }): string
export declare function securityHeaders(opts?: { dev?: boolean }): { key: string; value: string }[]
