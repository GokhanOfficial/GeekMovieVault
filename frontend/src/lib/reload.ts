/** Its own module because jsdom cannot replace `location.reload`; tests mock this. */
export function reloadPage() {
  window.location.reload()
}
