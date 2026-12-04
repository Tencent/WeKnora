// Synthetic browser fixture transport; production auth is covered separately.
export async function get(url: string) { return (await fetch(url)).json() }
