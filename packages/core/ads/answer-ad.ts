/** What a real ad is on our page: plain text and one link. No picture, script or tracking address. */
export interface AnswerAd {
  brand: string;
  title: string;
  text: string;
  cta: string;
  /** Opens Gravity's click page, which leads to the advertiser. */
  href: string;
  /** Handed back once when the card has been seen. */
  view?: string;
}

/** Why there is no real ad; says nothing about the reader. */
export type NoAdReason = "off" | "country" | "not_here" | "no_topic" | "limit" | "no_ad";

export interface AnswerAdReply {
  ad: AnswerAd | null;
  reason?: NoAdReason;
}
