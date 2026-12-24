const canceled = new WeakMap<HTMLImageElement, Array<[name: string, value: string]>>()

/**
 * Ref for an `<img>`: gives up its download when the picture leaves the page.
 *
 * A browser finishes loading an `<img>` that was removed from the document, so
 * on a slow line the previous page's artwork would hold up the next page's data.
 */
export function cancelUnfinishedImage(img: HTMLImageElement | null) {
  if (!img) return
  // StrictMode runs a ref twice on the same element: put back what the first cleanup took.
  for (const [name, value] of canceled.get(img) ?? []) img.setAttribute(name, value)
  canceled.delete(img)

  return () => {
    if (img.complete) return
    const taken: Array<[string, string]> = []
    // `srcset` too: with it left in place the browser simply picks from there.
    for (const name of ['srcset', 'src']) {
      const value = img.getAttribute(name)
      if (value === null) continue
      taken.push([name, value])
      img.removeAttribute(name)
    }
    canceled.set(img, taken)
  }
}
