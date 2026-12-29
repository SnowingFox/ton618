/** Edge of a stored picture: enough for 128px on a sharp screen. */
export const PICTURE_EDGE = 256;

/** The square in the middle of an image: a picture is shown square, so nothing is squeezed. */
export function middleSquare(width: number, height: number): { x: number; y: number; edge: number } {
  const edge = Math.min(width, height);
  return { x: Math.round((width - edge) / 2), y: Math.round((height - edge) / 2), edge };
}

/** Whatever image the browser can read, as a small square PNG in base64. */
export async function pictureFromFile(file: File): Promise<string> {
  const image = await createImageBitmap(file).catch(() => null);
  if (!image) throw new Error("This file is not a picture that can be read.");
  try {
    const { x, y, edge } = middleSquare(image.width, image.height);
    const size = Math.min(PICTURE_EDGE, Math.max(1, edge));
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = size;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("This browser can't resize pictures.");
    context.imageSmoothingQuality = "high";
    context.drawImage(image, x, y, edge, edge, 0, 0, size, size);
    return canvas.toDataURL("image/png").slice("data:image/png;base64,".length);
  } finally {
    image.close();
  }
}
