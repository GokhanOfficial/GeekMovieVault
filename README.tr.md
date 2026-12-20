# GeekMovieVault

[English](README.md) | [Türkçe](README.tr.md)

[![CI](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/ci.yml/badge.svg)](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/ci.yml)
[![Container Images](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/image.yml/badge.svg)](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/image.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**GeekMovieVault**, kataloğunu **TMDB** üzerinden alan, operatör tarafından eklenen **Stremio** manifestlerini ve eklenti paketlerini izole bir **Node.js** sidecar sürecinde çalıştıran ve **Nginx** arkasındaki **Go** API üzerinden HMAC-imzalı akış/remux sağlayan, kendi sunucunuzda barındırabileceğiniz (self-hosted) bir film, dizi ve anime arşiv platformudur.

> **Yasal Uyarı:** GeekMovieVault **hiçbir medya içeriği ve ön-yüklü üçüncü taraf yayın kaynağı içermez veya dağıtmaz**. Katalog verileri kendi TMDB API anahtarınızla çekilir. Yönetim panelinden eklenen harici eklenti veya manifestlerin seçimi ve yasal sorumluluğu tamamen sunucu operatörüne aittir.

---

## Öne Çıkan Özellikler

- **TMDB Destekli Katalog & Kişisel Kütüphane**: Anasayfa rafları, arama, tür/yıl keşfi, sezon/bölüm detayları, İzleme Listesi, Favoriler, Koleksiyonlar, İzlenenler geçmişi ve Kaldığın Yerden Devam Et.
- **Yönetim Panelinden Dinamik Eklenti & Canlı TV**: `/admin/manifests` ekranından standart Stremio HTTP eklentileri veya JavaScript eklenti manifestleri ekleyin; sağlayıcıları ve anasayfa kataloglarını panelden açıp kapatın; her paket için **SHA-256 bütünlük kilidi** uygulayın.
- **Akıllı Kaynak Keşfi & Sıralama**: Kademeli NDJSON kaynak akışı (`/sources/stream`) ve zamanla en hızlı/güvenilir sağlayıcıları otomatik öğrenen **EWMA karma puanlama** (başarı oranı, kullanım bonusu, gecikme cezası, otomatik karantina ve keşif yuvaları).
- **Gömülü Web Oynatıcı & Pure-Remux**: **ArtPlayer** + tembel yüklenen `hls.js` ile ses dili, altyazı ve gecikme ayarları oynatıcı içindeki tek panelde (`TrackPanel`); ayrıca yeniden kodlama yapmadan (`ffmpeg -c copy`) MKV/DUAL→HLS oynatma ve HLS→MKV indirme.
- **Aynı Origin'den İmzalı Akış**: HLS oynatma listelerini `JWT_SECRET` türevli kısa ömürlü **HMAC-SHA256** imzalı adreslere dönüştürür; kaynak başlıkları tarayıcıya sızmaz ve imzasız proxy ucu açılmaz.
- **İzleme Senkronizasyonu & Giriş Atlama**: **Trakt** ve **SIMKL** (OAuth PKCE), **MDBList** entegrasyonu ve **IntroDB** / **TheIntroDB** / **AniSkip** üzerinden otomatik intro/outro atlama.
- **Varsayılan Olarak Güvenli**: Standart **OIDC** (Authorization Code + PKCE `S256`) ve yönetici onay kuyruğu, varsayılan olarak kapalı (fail-closed) `/admin` erişimi (`ADMIN_EMAILS` / `ADMIN_SUBS`), salt-okunur Go konteyneri (`uid 10001`), iç ağda izole sidecar (`uid 10002`) ve hem Go hem Node.js katmanında **3 katmanlı SSRF koruması**.

---

## Mimari

```mermaid
flowchart LR
    Browser["Web Tarayıcı (React + ArtPlayer)"] -->|HTTPS| Proxy["Reverse Proxy (Traefik / Caddy / Nginx)"]
    Proxy --> Frontend["frontend (Nginx SPA + Stream Proxy)"]
    Frontend -->|/api/*| App["app (Go API, SQLite WAL, ffmpeg)"]
    App -->|Metadata| TMDB["TMDB API"]
    App -->|OIDC| IDP["OIDC Sağlayıcı (Casdoor / Authentik / Keycloak)"]
    App -->|İç Ağ :8090| Sidecar["provider (İzole Node.js Sidecar)"]
    Sidecar -->|SSRF Korumalı| Addons["Operatörün Eklediği Eklentiler / Manifestler"]
    App -->|HMAC İmzalı HLS / Pure-Remux| Media["Çözümlenen Medya Akışları"]
```

| Servis | Teknoloji | Görev | Güvenlik Sınırı |
|---|---|---|---|
| `frontend` | React 18, TypeScript, Vite, Tailwind, ArtPlayer, Nginx | SPA sunumu, CSP ve güvenlik başlıkları, tamponsuz NDJSON/akış proxy'si | Host koruması, sıkı CSP, `X-Forwarded-For` sıfırlama |
| `app` | Go 1.26, `chi/v5`, SQLite WAL, `ffmpeg` | OIDC kimlik doğrulama, TMDB kataloğu, kütüphane, watch-sync, imzalı HLS & pure-remux | `uid 10001`, `read_only: true`, `cap_drop: ALL`, `no-new-privileges` |
| `provider` | Node 24 Alpine, `cheerio` | Operatörün eklediği Stremio HTTP eklentileri ve JS paketleri için izole çalışma ortamı | `uid 10002`, sadece iç ağ, DB/sır erişimi yok, 3 katmanlı SSRF koruması |

Teknik ayrıntılar için [docs/architecture.md](docs/architecture.md) dosyasına bakın.

---

## Hızlı Kurulum

### 1. Gereksinimler

- Docker ve Docker Compose v2
- Ücretsiz bir [TMDB API](https://www.themoviedb.org/settings/api) Read Access Token (`TMDB_READ_TOKEN`) veya v3 API Anahtarı (`TMDB_API_KEY`)
- OpenID Connect destekli bir kimlik sağlayıcı (Casdoor, Authentik, Keycloak, Authelia vb.)

### 2. Ortam Değişkenlerini Hazırlayın

```bash
git clone https://github.com/GokhanOfficial/GeekMovieVault.git
cd GeekMovieVault
cp .env.example .env
```

Güçlü bir `JWT_SECRET` üretin (en az 32 karakter) ve `.env` dosyasını doldurun:

```bash
openssl rand -base64 48
```

Zorunlu temel değişkenler:

```env
JWT_SECRET=<uretilen-rastgele-anahtar>
OIDC_ISSUER=https://auth.example.com
OIDC_CLIENT_ID=<oidc-client-id>
OIDC_CLIENT_SECRET=<oidc-client-secret>
OIDC_REDIRECT_URI=https://movies.example.com/api/auth/oidc/callback
ADMIN_EMAILS=admin@example.com
TMDB_READ_TOKEN=<tmdb-v4-read-token>
TMDB_API_KEY=<tmdb-v3-api-key>
```

### 3. Veri Dizinini Hazırlayıp Başlatın

`app` konteyneri `uid 10001:10001` olarak ve salt-okunur dosya sistemiyle çalışır:

```bash
mkdir -p ./data
sudo chown -R 10001:10001 ./data
docker compose up -d
```

Web arayüzü varsayılan olarak `127.0.0.1:5050` üzerinde dinler (önüne HTTPS reverse proxy yerleştirin).

### 4. Hazır GHCR İmajlarıyla Kullanım

`main` dalına her push sonrasında hazır `linux/amd64` imajları yayınlanır:

- `ghcr.io/gokhanofficial/geekmovievault-app:latest`
- `ghcr.io/gokhanofficial/geekmovievault-frontend:latest`
- `ghcr.io/gokhanofficial/geekmovievault-provider:latest`

Canlı sunucu `docker-compose.override.yml` örneği, reverse proxy ayarları ve SQLite yedekleme adımları için [docs/deployment.md](docs/deployment.md) rehberine bakın.

### 5. Eklenti Ekleme (Yönetim Paneli)

GeekMovieVault boş bir eklenti kayıt defteriyle başlar. `ADMIN_EMAILS` veya `ADMIN_SUBS` içinde tanımlı bir yönetici hesabıyla giriş yaptıktan sonra:

1. **`/admin/manifests`** sayfasını açın.
2. Stremio uyumlu bir manifest URL'si ekleyin.
3. Algılanan katalog ve sağlayıcıları inceleyip dilediklerinizi anasayfada/kaynak havuzunda etkinleştirin; bir paket güncellendiğinde SHA-256 özetini onaylayın.

---

## Dokümantasyon

- [Mimari ve Güvenlik Modeli (EN)](docs/architecture.md)
- [Canlı Dağıtım ve Reverse Proxy Rehberi (EN)](docs/deployment.md)
- [Sidecar ve Eklenti Sözleşmesi (EN)](docs/addons-contract.md)
- [Yerel Geliştirme ve Testler (EN)](docs/development.md)
- [Güvenlik Politikası](SECURITY.md)
- [Katkı Rehberi](CONTRIBUTING.md)

---

## Yol Haritası

- **Çok Dilli Arayüz (i18n)**: Türkçe ve İngilizce başta olmak üzere genişletilebilir çoklu dil desteği (şu an arayüz ağırlıklı olarak Türkçe, dokümantasyon ise çift dillidir).
- **Kullanıcı Bazlı Başlık İzolasyonu**: Akış üst başlıklarının oynatma oturumu (nonce) bazında ayrıştırılması.
- **Görsel Proxy**: Daha sıkı `img-src` CSP politikası için isteğe bağlı sunucu taraflı görsel proxy'si.

---

## Lisans

[MIT Lisansı](LICENSE) ile lisanslanmıştır.
