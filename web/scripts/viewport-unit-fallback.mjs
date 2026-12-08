// PostCSS plugin: before every declaration that uses the dynamic viewport units (dvh, svh, lvh and the w variants) it
// adds the same declaration in plain vh / vw. Edge and Chrome before version 108 drop declarations with those units,
// so without the fallback `height: 100dvh` left the page shell only as tall as its content.
const dynamicUnit = /(\d)(?:d|s|l)v([hw])\b/g

export default function viewportUnitFallback() {
  return {
    postcssPlugin: 'swr-viewport-unit-fallback',
    Declaration(decl) {
      if (!/\d(?:d|s|l)v[hw]\b/.test(decl.value)) return
      const fallback = decl.value.replace(dynamicUnit, '$1v$2')
      const previous = decl.prev()
      if (previous && previous.type === 'decl' && previous.prop === decl.prop && previous.value === fallback) return
      decl.cloneBefore({ value: fallback })
    },
  }
}
viewportUnitFallback.postcss = true
