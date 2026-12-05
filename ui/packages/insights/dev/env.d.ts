// Vite's ?inline suffix gives a stylesheet's compiled text.
declare module "*.css?inline" {
  const css: string
  export default css
}
