import { handleAnswerAdView } from "@ton618/core/ads/gravity-ad-handler"
import { adOptions } from "@/lib/ad-options"

/** The card was on screen: this server tells Gravity, the browser does not. */
export const POST = (request: Request) => handleAnswerAdView(request, adOptions())
