// CSS modules resolve to a class-name map, as in the Next and Vite builds that compile this package.
declare module "*.module.css" {
  const classes: { readonly [key: string]: string }
  export default classes
}
