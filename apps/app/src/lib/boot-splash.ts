/**
 * The web boot screen (public/index.html, #boot-splash): logo, name and a
 * spinner painted with the HTML while the JS bundle downloads. The app
 * removes it once it draws its first screen. Native has no such element.
 */
export function hideBootSplash(
  doc: Pick<Document, 'getElementById'> | undefined = globalDocument(),
) {
  doc?.getElementById('boot-splash')?.remove();
}

function globalDocument(): Document | undefined {
  return typeof document === 'undefined' ? undefined : document;
}
