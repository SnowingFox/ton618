/**
 * Gravity asks for consent signals for people in the EU, the EEA, the UK and the US. We have no
 * consent prompt, so nobody there gets a real ad, and neither does anybody whose country is unknown.
 */
const NO_REAL_ADS = new Set(
  (
    "AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE " + // EU
    "IS LI NO CH " + // EEA and Switzerland
    "GB GG JE IM GI " + // UK and its islands
    "GF GP MQ RE YT MF PM AX " + // parts of EU countries with a code of their own
    "US PR GU VI AS MP UM" // US and its territories
  ).split(" "),
);

/** `code` is what the edge network reports (CF-IPCountry). XX and T1 mean unknown and Tor. */
export function realAdsAllowedIn(code: string | null | undefined): boolean {
  const country = code?.trim().toUpperCase() ?? "";
  return /^[A-Z]{2}$/.test(country) && country !== "XX" && !NO_REAL_ADS.has(country);
}
