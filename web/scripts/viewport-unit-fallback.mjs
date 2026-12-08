// PostCSS plugin for the dynamic viewport units (dvh, svh, lvh and the w variants), which Edge and Chrome before version
// 108 do not know. In every rule the values are written with plain vh / vw, and the original values follow in an
// `@supports (height: 1dvh)` copy of the rule right after it, so only browsers that know the units use them.
//
// A second declaration with the old unit placed before is not enough: a custom property, or any value containing
// var(), is accepted when the style sheet is read and only found invalid when used, and then falls back to the
// property's initial value — dialogs lost their padding and height limit that way in Edge 92.
const dynamicUnit = /(\d)(?:d|s|l)v([hw])\b/g
const usesDynamicUnit = /\d(?:d|s|l)v[hw]\b/
const condition = '(height: 1dvh)'

export default function viewportUnitFallback() {
  return {
    postcssPlugin: 'swr-viewport-unit-fallback',
    Once(root, { AtRule }) {
      root.walkRules((rule) => {
        const parent = rule.parent
        if (parent?.type === 'atrule' && (parent.name === 'supports' && parent.params === condition || /keyframes$/i.test(parent.name))) return
        const dynamic = (rule.nodes || []).filter(node => node.type === 'decl' && usesDynamicUnit.test(node.value))
        if (!dynamic.length) return
        const modern = rule.clone({ nodes: [] })
        for (const decl of dynamic) {
          modern.append(decl.clone())
          decl.value = decl.value.replace(dynamicUnit, '$1v$2')
        }
        const supports = new AtRule({ name: 'supports', params: condition })
        supports.append(modern)
        rule.after(supports)
      })
    },
  }
}
viewportUnitFallback.postcss = true
