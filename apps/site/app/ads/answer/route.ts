import { handleAnswerAdRequest } from "@ton618/core/ads/gravity-ad-handler"
import { adOptions } from "@/lib/ad-options"

/** The real ad under an answer, or why there is none (packages/core/ads). */
export const POST = (request: Request) => handleAnswerAdRequest(request, adOptions())
