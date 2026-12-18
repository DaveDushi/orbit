/**
 * The benchmark's test site (bench/browser.ts serves it): a shop with the usual noise of real sites (a top menu, a
 * category list of 60 items, a footer of 40 links, a cookie banner), a search with an orders table, a contact form
 * with 10 fields, and a blog of 3 articles.
 */
const nav = `<header><nav aria-label="Top">${["Home", "Shop", "Deals", "New", "Brands", "Gift cards", "Help", "Stores", "Blog", "Account", "Cart", "Wishlist", "Orders", "Contact"].map((n, i) => `<a href="/?nav=${i}">${n}</a>`).join(" ")}</nav>
<div role="dialog" aria-label="Cookies"><p>We use cookies to improve the site.</p><button>Accept all</button><button>Settings</button></div></header>`
const side = `<aside><h2>Categories</h2><ul>${Array.from({ length: 60 }, (_, i) => `<li><a href="/c/${i}">Category ${i + 1}</a></li>`).join("")}</ul></aside>`
const foot = `<footer>${Array.from({ length: 40 }, (_, i) => `<a href="/f/${i}">Footer link ${i + 1}</a>`).join(" ")}<p>© 2026 Bench Shop. All rights reserved.</p></footer>`
const shell = (title: string, main: string) => `<!doctype html><html><head><title>${title}</title></head><body>${nav}${side}<main>${main}</main>${foot}</body></html>`

const orders = Array.from({ length: 40 }, (_, i) => `<tr><td>ORD-${1000 + i}</td><td>2026-12-${String((i % 28) + 1).padStart(2, "0")}</td><td>${["Blue mug", "Desk lamp", "Notebook", "Pen set"][i % 4]}</td><td>$${(12.5 + i * 3.25).toFixed(2)}</td><td>${i % 5 ? "Shipped" : "Pending"}</td></tr>`).join("")

export function page(path: string, query: URLSearchParams): string {
	if (path === "/") return shell("Bench Shop", `<h1>Welcome</h1><form role="search" action="/search"><input type="search" name="q" aria-label="Search orders"><button>Search</button></form><p>Find your orders, products and more.</p>`)
	if (path === "/search")
		return shell(`Results for ${query.get("q")}`, `<h1>Results for “${query.get("q")}”</h1><p>40 orders found.</p><div id="results">Loading…</div><script>setTimeout(() => { document.getElementById('results').innerHTML = '<table aria-label="Orders"><thead><tr><th>Order</th><th>Date</th><th>Item</th><th>Total</th><th>Status</th></tr></thead><tbody>${orders}</tbody></table>' }, 400)</script>`)
	if (path === "/contact")
		return shell("Contact us", `<h1>Contact us</h1><form action="/thanks"><label>First name <input name="first" required></label><label>Last name <input name="last" required></label><label>Email <input name="email" type="email" required></label><label>Company <input name="company"></label><label>Phone <input name="phone" type="tel"></label><label>Country <select name="country"><option>Choose…</option><option>Canada</option><option>Israel</option><option>United States</option></select></label><fieldset><legend>Plan</legend><label><input type="radio" name="plan" value="basic"> Basic</label><label><input type="radio" name="plan" value="pro"> Pro</label></fieldset><label>Topic <select name="topic"><option>Sales</option><option>Support</option><option>Billing</option></select></label><label>Message <textarea name="message"></textarea></label><label><input type="checkbox" name="news"> Send me the newsletter</label><button type="submit">Send</button></form>`)
	if (path === "/thanks") return shell("Thanks", `<h1>Thanks, ${query.get("first")}!</h1><p role="status">We got your message about ${query.get("topic")} (${query.get("plan")} plan, ${query.get("country")}). We answer ${query.get("email")} within a day.</p>`)
	if (path === "/blog") return shell("Blog", `<h1>Blog</h1><ul>${[1, 2, 3].map((n) => `<li><a href="/blog/${n}">Article ${n}: ${["Shipping in winter", "Our new mugs", "Gift guide 2026"][n - 1]}</a></li>`).join("")}</ul>`)
	const article = /^\/blog\/(\d)$/.exec(path)
	if (article) {
		const n = Number(article[1])
		const body = Array.from({ length: 12 }, (_, i) => `<p>Paragraph ${i + 1} of article ${n}. ${"This part explains details of the topic with enough words to look like a real article. ".repeat(3)}</p>`).join("")
		return shell(`Article ${n}`, `<article><h1>Article ${n}</h1>${body}</article><h2>Related</h2><ul>${Array.from({ length: 8 }, (_, i) => `<li><a href="/blog/${(i % 3) + 1}?r=${i}">Related post ${i + 1}</a></li>`).join("")}</ul>`)
	}
	return shell("Not found", "<h1>Not found</h1>")
}
