//! The image proxy behind `GET /api/v1/image`: outside images in messages, pages, comments and link cards load
//! through Orbit, so the other server sees Orbit's address instead of the reader's, and gets no cookie and no
//! `Referer`. Nothing is stored.
//!
//! A member picks the URL, so the fetch must not reach the server's own network (SSRF):
//!
//! - only `http(s)` URLs without credentials, at most [`MAX_URL_BYTES`]; an IP address in the URL is checked
//!   directly ([`is_public_ip`]);
//! - a host name resolves through [`PublicResolver`], which keeps public addresses only. reqwest connects to
//!   exactly the addresses it returns, so there is no second lookup a DNS rebind could change;
//! - reqwest follows no redirect: [`ImageProxy`] follows up to [`MAX_REDIRECTS`] itself and checks each hop the
//!   same way;
//! - no proxy from the environment (it would resolve the host itself), no cookie store, no `Referer`, no
//!   `Authorization`: the request carries nothing of the reader;
//! - [`FETCH_TIMEOUT`] for the wait for a free fetch and all hops together; one user has at most
//!   [`MAX_USER_FETCHES`] fetches at once, and the server at most the Admin → Limits value;
//! - the body is read in chunks and dropped past [`MAX_IMAGE_BYTES`], and the bytes must sniff as PNG, JPEG, GIF,
//!   WebP or AVIF (never SVG, which can hold scripts). The answer's own content type is not trusted.
//!
//! Ported from upstream coollabsio/orbit fd6702d9 (`mail_image_proxy.rs`, image fetches only).

use std::collections::HashMap;
use std::net::{IpAddr, SocketAddr};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use orbit_platform::{Id, PublicResolver, is_public_ip};
use reqwest::dns::{Addrs, Name, Resolve, Resolving};
use reqwest::header::{ACCEPT, LOCATION};
use thiserror::Error;
use tokio::sync::{OwnedSemaphorePermit, Semaphore};
use url::{Host, Url};

/// Largest image the proxy passes on.
pub const MAX_IMAGE_BYTES: usize = 5 * 1024 * 1024;
/// Redirects followed for one image.
pub const MAX_REDIRECTS: usize = 3;
/// Time for one image: the wait for a free fetch and every hop.
pub const FETCH_TIMEOUT: Duration = Duration::from_secs(10);
const CONNECT_TIMEOUT: Duration = Duration::from_secs(5);
const MAX_URL_BYTES: usize = 4096;
/// Fetches at once on this server until Admin → Limits sets another number; more wait.
pub const DEFAULT_FETCHES: u32 = 32;
/// The highest limit that Admin → Limits can set.
pub const MAX_FETCHES_LIMIT: u32 = 256;
/// Fetches at once for one user; more wait (about what a browser sends to one host).
pub const MAX_USER_FETCHES: usize = 6;
const USER_AGENT: &str = "Mozilla/5.0 (compatible; OrbitImageProxy/1.0)";
const IMAGE_ACCEPT: &str = "image/avif,image/webp,image/png,image/jpeg,image/gif";

#[derive(Debug, Error)]
pub enum ImageProxyError {
    /// Not an `http(s)` URL, or a target that is not public (also after a redirect).
    #[error("the image URL names a target that is not public")]
    Refused,
    #[error("the image redirects more than {MAX_REDIRECTS} times")]
    TooManyRedirects,
    #[error("the image host answered {0}")]
    Status(u16),
    #[error("the image is larger than {MAX_IMAGE_BYTES} bytes")]
    TooLarge,
    /// The body is not one of the allowed image types.
    #[error("the response is not an allowed image")]
    NotImage,
    #[error("the image could not be fetched: {0}")]
    Fetch(String),
}

/// A fetched image.
#[derive(Debug)]
pub struct ProxiedImage {
    /// The type sniffed from the bytes.
    pub content_type: &'static str,
    pub bytes: Vec<u8>,
}

pub struct ImageProxy {
    client: reqwest::Client,
    /// Replaced by a new one when the limit changes: fetches in progress end on the old one.
    fetches: Mutex<(usize, Arc<Semaphore>)>,
    users: UserTurns,
    test_hosts: Arc<HashMap<String, SocketAddr>>,
}

impl Default for ImageProxy {
    fn default() -> Self {
        Self::new()
    }
}

impl ImageProxy {
    #[must_use]
    pub fn new() -> Self {
        Self::build(HashMap::new())
    }

    /// Tests only: each host name in `hosts` resolves to its address without the public address check, over
    /// plain HTTP (a local test server); every other target is checked as usual.
    #[doc(hidden)]
    #[must_use]
    pub fn with_test_hosts(hosts: HashMap<String, SocketAddr>) -> Self {
        Self::build(hosts)
    }

    fn build(hosts: HashMap<String, SocketAddr>) -> Self {
        let test_hosts: Arc<HashMap<String, SocketAddr>> = Arc::new(
            hosts
                .into_iter()
                .map(|(host, address)| (host.to_ascii_lowercase(), address))
                .collect(),
        );
        let client = reqwest::Client::builder()
            .user_agent(USER_AGENT)
            .connect_timeout(CONNECT_TIMEOUT)
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .referer(false)
            .dns_resolver(Arc::new(TestHostsOrPublic {
                test_hosts: Arc::clone(&test_hosts),
            }))
            .build()
            .expect("the image proxy client builds");
        let limit = DEFAULT_FETCHES as usize;
        Self {
            client,
            fetches: Mutex::new((limit, Arc::new(Semaphore::new(limit)))),
            users: UserTurns::default(),
            test_hosts,
        }
    }

    /// Lets `limit` fetches run at once (Admin → Limits). Fetches in progress or waiting keep the old limit
    /// until they end.
    pub fn set_max_fetches(&self, limit: usize) {
        let mut fetches = self.fetches.lock().unwrap_or_else(PoisonError::into_inner);
        if fetches.0 != limit {
            *fetches = (limit, Arc::new(Semaphore::new(limit)));
        }
    }

    /// Fetches the image at `raw` for `user` (see the module docs for the rules). The waits for the user's and
    /// the server's turn count in [`FETCH_TIMEOUT`].
    pub async fn fetch_for(&self, user: Id, raw: &str) -> Result<ProxiedImage, ImageProxyError> {
        let url = target(raw)?;
        let fetches = Arc::clone(
            &self
                .fetches
                .lock()
                .unwrap_or_else(PoisonError::into_inner)
                .1,
        );
        tokio::time::timeout(FETCH_TIMEOUT, async {
            let _turn = self.users.wait(user).await;
            let _permit = fetches
                .acquire()
                .await
                .map_err(|_| ImageProxyError::Fetch("the proxy is closed".to_owned()))?;
            let bytes = self.follow(url).await?;
            let content_type = sniff_image(&bytes).ok_or(ImageProxyError::NotImage)?;
            Ok(ProxiedImage {
                content_type,
                bytes,
            })
        })
        .await
        .map_err(|_| ImageProxyError::Fetch("timed out".to_owned()))?
    }

    async fn follow(&self, mut url: Url) -> Result<Vec<u8>, ImageProxyError> {
        for hop in 0..=MAX_REDIRECTS {
            let mut request_url = url.clone();
            if request_url
                .host_str()
                .is_some_and(|host| self.test_hosts.contains_key(&host.to_ascii_lowercase()))
            {
                let _ = request_url.set_scheme("http");
            }
            let response = self
                .client
                .get(request_url)
                .header(ACCEPT, IMAGE_ACCEPT)
                .send()
                .await
                .map_err(fetch_error)?;
            let status = response.status();
            if status.is_redirection() {
                if hop == MAX_REDIRECTS {
                    return Err(ImageProxyError::TooManyRedirects);
                }
                let location = response
                    .headers()
                    .get(LOCATION)
                    .and_then(|value| value.to_str().ok())
                    .ok_or(ImageProxyError::Status(status.as_u16()))?;
                let next = url.join(location).map_err(|_| ImageProxyError::Refused)?;
                url = target(next.as_str())?;
                continue;
            }
            if !status.is_success() {
                return Err(ImageProxyError::Status(status.as_u16()));
            }
            return read_body(response).await;
        }
        Err(ImageProxyError::TooManyRedirects)
    }
}

/// `raw` as a URL that may be fetched: `http(s)`, no credentials, and an IP address only when it is public. A
/// host name is checked when it resolves ([`PublicResolver`]).
pub fn target(raw: &str) -> Result<Url, ImageProxyError> {
    if raw.len() > MAX_URL_BYTES {
        return Err(ImageProxyError::Refused);
    }
    let mut url = Url::parse(raw).map_err(|_| ImageProxyError::Refused)?;
    url.set_fragment(None);
    if !matches!(url.scheme(), "http" | "https")
        || !url.username().is_empty()
        || url.password().is_some()
    {
        return Err(ImageProxyError::Refused);
    }
    let allowed = match url.host() {
        Some(Host::Domain(_)) => true,
        Some(Host::Ipv4(ip)) => is_public_ip(IpAddr::V4(ip)),
        Some(Host::Ipv6(ip)) => is_public_ip(IpAddr::V6(ip)),
        None => false,
    };
    if !allowed {
        return Err(ImageProxyError::Refused);
    }
    standard_wikimedia_thumbnail(&mut url);
    Ok(url)
}

/// The thumbnail widths Wikimedia serves (<https://www.mediawiki.org/wiki/Common_thumbnail_sizes>). Since 2025 it
/// answers a direct request for any other width with 400 "Use thumbnail sizes listed on https://w.wiki/GHai", in
/// every browser too, and old links (and AI agents) still use widths such as `280px`.
const WIKIMEDIA_THUMBNAIL_WIDTHS: [u32; 11] =
    [20, 40, 60, 120, 250, 330, 500, 960, 1280, 1920, 3840];

/// A Wikimedia thumbnail (`…/thumb/…/280px-Name.png`) of another width asks for the next larger standard width,
/// as MediaWiki itself rounds such a request. The page shows it at the size it is given.
fn standard_wikimedia_thumbnail(url: &mut Url) {
    if url.host_str() != Some("upload.wikimedia.org") || !url.path().contains("/thumb/") {
        return;
    }
    let path = url.path().to_owned();
    let Some((folder, name)) = path.rsplit_once('/') else {
        return;
    };
    // `280px-Name.png`, or with a prefix such as `lossy-page1-280px-Name.jpg`.
    let Some(px) = name.find("px-") else {
        return;
    };
    let start = name[..px]
        .rfind(|c: char| !c.is_ascii_digit())
        .map_or(0, |index| index + 1);
    if start > 0 && !name[..start].ends_with('-') {
        return;
    }
    let Ok(width) = name[start..px].parse::<u32>() else {
        return;
    };
    if let Some(step) = WIKIMEDIA_THUMBNAIL_WIDTHS
        .into_iter()
        .find(|step| *step >= width)
        .filter(|step| *step != width)
    {
        url.set_path(&format!("{folder}/{}{step}{}", &name[..start], &name[px..]));
    }
}

async fn read_body(mut response: reqwest::Response) -> Result<Vec<u8>, ImageProxyError> {
    if response
        .content_length()
        .is_some_and(|length| length > MAX_IMAGE_BYTES as u64)
    {
        return Err(ImageProxyError::TooLarge);
    }
    let mut bytes = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(fetch_error)? {
        if bytes.len() + chunk.len() > MAX_IMAGE_BYTES {
            return Err(ImageProxyError::TooLarge);
        }
        bytes.extend_from_slice(&chunk);
    }
    Ok(bytes)
}

fn fetch_error(error: reqwest::Error) -> ImageProxyError {
    if error.is_timeout() {
        ImageProxyError::Fetch("timed out".to_owned())
    } else {
        ImageProxyError::Fetch(error.without_url().to_string())
    }
}

/// The type of an image from its first bytes: PNG, JPEG, GIF, WebP or AVIF. Anything else (SVG, HTML) is `None`.
#[must_use]
pub fn sniff_image(bytes: &[u8]) -> Option<&'static str> {
    if bytes.starts_with(b"\x89PNG\r\n\x1a\n") {
        Some("image/png")
    } else if bytes.starts_with(b"\xff\xd8\xff") {
        Some("image/jpeg")
    } else if bytes.starts_with(b"GIF87a") || bytes.starts_with(b"GIF89a") {
        Some("image/gif")
    } else if bytes.len() >= 12 && bytes.starts_with(b"RIFF") && &bytes[8..12] == b"WEBP" {
        Some("image/webp")
    } else if is_avif(bytes) {
        Some("image/avif")
    } else {
        None
    }
}

/// An ISO BMFF `ftyp` box whose major or compatible brands include `avif` or `avis`.
fn is_avif(bytes: &[u8]) -> bool {
    if bytes.len() < 16 || &bytes[4..8] != b"ftyp" {
        return false;
    }
    let box_len = u32::from_be_bytes([bytes[0], bytes[1], bytes[2], bytes[3]]) as usize;
    let end = box_len.clamp(16, 256).min(bytes.len());
    let is_avif_brand = |brand: &[u8]| brand == b"avif" || brand == b"avis";
    // Major brand at 8..12, minor version at 12..16, then compatible brands.
    is_avif_brand(&bytes[8..12]) || bytes[16..end].chunks_exact(4).any(is_avif_brand)
}

/// The fetches each user has in progress. A user's entry goes when their last turn ends.
#[derive(Default)]
struct UserTurns {
    users: Arc<Mutex<HashMap<Id, Arc<Semaphore>>>>,
}

/// One fetch of a user; dropping it frees the turn.
struct UserTurn {
    permit: Option<OwnedSemaphorePermit>,
    user: Id,
    users: Arc<Mutex<HashMap<Id, Arc<Semaphore>>>>,
}

impl UserTurns {
    async fn wait(&self, user: Id) -> UserTurn {
        let gate = Arc::clone(
            self.users
                .lock()
                .unwrap_or_else(PoisonError::into_inner)
                .entry(user)
                .or_insert_with(|| Arc::new(Semaphore::new(MAX_USER_FETCHES))),
        );
        let permit = gate
            .acquire_owned()
            .await
            .expect("a user's fetch gate is never closed");
        UserTurn {
            permit: Some(permit),
            user,
            users: Arc::clone(&self.users),
        }
    }
}

impl Drop for UserTurn {
    fn drop(&mut self) {
        let mut users = self.users.lock().unwrap_or_else(PoisonError::into_inner);
        drop(self.permit.take());
        // Only the map holds the gate: nobody has a turn or waits for one.
        if users
            .get(&self.user)
            .is_some_and(|gate| Arc::strong_count(gate) == 1)
        {
            users.remove(&self.user);
        }
    }
}

/// [`PublicResolver`], except for the test hosts of [`ImageProxy::with_test_hosts`].
struct TestHostsOrPublic {
    test_hosts: Arc<HashMap<String, SocketAddr>>,
}

impl Resolve for TestHostsOrPublic {
    fn resolve(&self, name: Name) -> Resolving {
        if let Some(address) = self
            .test_hosts
            .get(&name.as_str().to_ascii_lowercase())
            .copied()
        {
            return Box::pin(async move { Ok(Box::new(std::iter::once(address)) as Addrs) });
        }
        PublicResolver.resolve(name)
    }
}
