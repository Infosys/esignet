# eSignet OIDC UI

This is the user interface for eSignet Services, implementing OpenID Connect specifications. Built with React 19, TypeScript, Vite, and Tailwind CSS.

## Pages

| Route | Page | Description |
|-------|------|-------------|
| `/` | eSignet Details | Displays well-known endpoints from runtime configuration |
| `/login/signin` | Login | Authentication interface for sign-in |
| `/something-went-wrong` | Error | Generic error page with status code display |
| `/network-error` | Network Error | Shown when the app is offline or API is unreachable |
| `*` | Page Not Found | Catch-all for unmatched routes |

## Tech Stack

- **Framework:** React 19 + TypeScript (strict mode)
- **Build Tool:** Vite
- **Styling:** Tailwind CSS 4 + CSS custom properties
- **Routing:** React Router v7
- **Server State:** TanStack React Query
- **HTTP Client:** Axios (with CSRF token handling)
- **i18n:** i18next with browser language detection and HTTP backend
- **JWT/Crypto:** `jose` + Web Crypto API (no `crypto-js`)
- **UI Components:** Radix UI (dropdown menu, popover)
- **Testing:** Vitest + React Testing Library

## Prerequisites

- Node.js >= 18
- npm >= 9

## Getting Started

### Install dependencies

```bash
npm install
```

### Local development

```bash
npm run dev
```

The dev server starts at `http://localhost:5173` by default.

### Environment configuration

Runtime configuration is managed through `public/env-config.js`:

```javascript
window._env_ = {
  DEFAULT_LANG: 'en',
  DEFAULT_WELLKNOWN: '<encoded JSON array of well-known endpoints>',
  DEFAULT_THEME: '',
  DEFAULT_FAVICON: 'favicon.ico',
  DEFAULT_TITLE: 'eSignet',
  DEFAULT_FONT_URL: 'https://fonts.googleapis.com/css2?family=Montserrat:wght@300;400;500;600;700&display=swap',
};
```

Optional polling configuration:

| Variable | Default | Description |
|----------|---------|-------------|
| `POLLING_URL` | `/v1/esignet/actuator/health` | Health check endpoint |
| `POLLING_INTERVAL` | `10000` | Polling interval in ms |
| `POLLING_TIMEOUT` | `5000` | Polling timeout in ms |
| `POLLING_ENABLED` | `true` | Enable/disable network polling |

## Available Scripts

| Command | Description |
|---------|-------------|
| `npm run dev` | Start Vite dev server with HMR |
| `npm run build` | TypeScript check + production build |
| `npm run preview` | Preview production build locally |
| `npm run test` | Run all tests with Vitest |
| `npm run test:coverage` | Run tests with coverage report |
| `npm run typecheck` | TypeScript type checking only |
| `npm run lint` | Run ESLint |

## Theme Customization

To customize the theme, modify the CSS custom properties in `public/theme/variables.css`. Key variables include:

- `--primary-color` — Primary brand color (default: `#1262c9`)
- `--brand-logo-url` — Header brand logo
- `--footer-brand-logo-url` — Footer logo
- `--login-background` — Login page background color
- `--primary-button-*` — Primary button colors and states
- `--secondary-button-*` — Secondary button colors and states

UI feature toggles are configured in `public/theme/config.json`:

```json
{
  "background_logo": false,
  "footer": true
}
```

## Internationalization

Supported languages are configured in `public/locales/default.json`. Translation files are in `public/locales/`:

- `en.json` — English
- `ar.json` — Arabic (RTL)
- `hi.json` — Hindi
- `kn.json` — Kannada
- `km.json` — Khmer
- `ta.json` — Tamil

RTL languages are automatically detected and the `dir` attribute is set accordingly.

## Project Structure

```text
oidc-ui/
├── index.html                # Entry HTML
├── vite.config.ts            # Vite + Tailwind + Vitest config
├── tsconfig.json             # TypeScript config
├── package.json
├── public/
│   ├── env-config.js         # Runtime environment config
│   ├── theme-config.js       # Theme initialization script
│   ├── theme/
│   │   ├── variables.css     # CSS custom properties
│   │   └── config.json       # UI feature toggles
│   ├── locales/              # i18n translation files
│   └── images/               # Static image assets
└── src/
    ├── main.tsx              # Entry point
    ├── App.tsx               # Root component (i18n, QueryClient, RTL)
    ├── App.css               # Global styles + Tailwind
    ├── i18n.ts               # i18next configuration
    ├── types/                # Shared TypeScript interfaces
    ├── constants/            # Route paths, loading states, asset URLs
    ├── utils/                # Encoding, hashing (Web Crypto), parsing
    ├── services/             # API, config, CSS variable, lang config
    ├── components/           # NavHeader, Footer, LoadingIndicator
    ├── pages/                # Page components (Login, Error, 404, etc.)
    ├── routes/               # AppRouter with lazy-loaded routes
    └── __tests__/            # Test files mirroring src structure
```

## Custom flow components

The SDK renders standard flow components itself. Components that are specific to eSignet are registered in `src/main.tsx` (`extensions.components.renderers`) and live under `src/components/`. The renderer map is keyed by component **id** or component **type**, so a flow definition can use either.

### `QR_CODE` — wallet login over OpenID4VP

`QrCodeRenderer` (registered for type `QR_CODE`) implements the desktop side of the wallet login (mosip/esignet#2563), following the eSignet UXD Figma frames Desktop 05–12. It renders the wallet authorization URI as a QR code with the wallet logo in the middle, keeps the step polling, and swaps between these screens from the data the executor returns:

| Figma | Screen | When | What is shown |
|-------|--------|------|---------------|
| Desktop 05 | `loading` | The prompt rendered before the executor ran: the component submits the step's action once to create the request. | Ring spinner, "Preparing your login request…" |
| Desktop 06 | `error` | The executor answered without a URI (or reported `FAILED` before a request existed). | Red banner "We couldn't start the login with …" + the server's `openid4vpFailureReason` or "Check your internet connection…", and a full-width **Try again** button that submits the action again. |
| Desktop 07 | `waiting` | `PENDING` | Subtitle "Scan the QR code with your wallet app to log in", QR with the wallet logo, small ring + "Waiting for you to scan…", "QR code expires in **mm:ss**" (an amber pill once under 30 s), "Don't have …? Download now" linking to the store (when `openid4vpAppDownloadUri` or the component's `appDownloadUri` is set). |
| Desktop 08 | `scanned` | `STARTED` | Subtitle "Approve the request on your wallet to continue.", faded QR, "Continue in your wallet app. Don't close or refresh this page.". |
| Desktop 09 | `received` | `RECEIVED` | Subtitle "You approved the request on your wallet.", faded QR, small ring + "Verifying your credentials. Please don't close or refresh this page." |
| — | `verifying` | `VERIFIED`, `COMPLETED` | No QR; ring spinner, "Credential verified." / "Taking you to the next step…". |
| Desktop 10 | `failed` | `FAILED` after a request existed | Subtitle "You approved the request on your wallet.", faded QR, red "Credential verification failed. Please retry to sign in again." and a full-width **Retry** button that submits the action again (the executor starts a new request). |
| Desktop 11 | `expired` | `EXPIRED`, or the countdown ran out while still `PENDING` (a scanned request no longer expires on the device) | Faded QR, red "This QR code has expired. Please retry to sign in again.", a full-width **Retry** button that submits the action again (new request), and the download link. |
| Desktop 12 | `offline` | `navigator.onLine` is false | Amber banner "You're offline. We can't check the status of your login. We'll keep trying." above the QR and countdown. No button; polling pauses and resumes automatically. |

The step title above the component, "Login with *wallet*", is the flow's `BACK_BUTTON` page title with `align: center` and a `labelParams` entry that fills `{{param(walletName)}}` from `additionalData` (see [BACK_BUTTON label parameters](#back_button-label-parameters)).

**How polling works.** Every poll re-submits the step's poll action with no inputs through the SDK (`context.onSubmit`). The flow graph routes that action back to the executor, which answers with the *same* view and a refreshed `openid4vpStatus`; the component re-renders in place. The poll action is `component.action.ref` when set, otherwise the component's own `id`. While `PENDING` the component polls every `pollInterval` seconds (default 10); once the wallet has picked the request up it polls every `activePollInterval` seconds (default 3). The server can override the interval per response with `openid4vpPollInterval`. The same action is submitted automatically, once, when the component mounts without a wallet URI (that is how Desktop 05 happens); the guard lives outside the component because the SDK remounts renderers around every submit, and it allows a new attempt after 15 s.

> Known limitation: the SDK's `SignIn` swaps the card for a spinner while a submit is in flight, so each poll briefly hides the QR. A silent poll is not possible from a renderer today because the poll may be the call that completes or fails the flow, and only `SignIn` can process those responses.

**Component fields** (all optional except `id` and `type`):

| Field | Description |
|-------|-------------|
| `source` | `additionalData` key holding the URI to encode. Default `openid4vpWalletUri`. |
| `action.ref` | Flow action submitted on every poll (and once on mount to create the request). Default: the component `id`. |
| `label` | Subtitle above the QR; receives `walletName` as a parameter. Default `wallet.scan_title` ("Scan the QR code with your wallet app to log in"). |
| `size` | QR size in CSS pixels. Default 200. The logo is a quarter of it. |
| `walletName`, `walletLogoUrl`, `appDownloadUri` | Wallet display details; the matching `additionalData` keys win when present. |
| `pollInterval`, `activePollInterval` | Seconds between polls while pending / once active. |

**`additionalData` keys read on every response:**

| Key | Description |
|-----|-------------|
| `openid4vpWalletUri` | URI rendered as the QR (emitted by the executor). Any `openid4vp*` key without it means "the executor answered, but failed" → error screen. |
| `openid4vpStatus` | `PENDING` (default), `STARTED`, `RECEIVED`, `VERIFIED`, `COMPLETED`, `FAILED`, `EXPIRED`. Case-insensitive. |
| `openid4vpExpiresAt` / `openid4vpExpiresIn` | Absolute expiry (ISO-8601 or epoch) or seconds left; drives the countdown while `PENDING`. A relative value is anchored the first time it is seen for a URI. |
| `openid4vpPollInterval` | Seconds between polls; overrides the component defaults. |
| `openid4vpFailureReason` | Message shown on the error screen (Desktop 06) for `FAILED`; the `failed` screen shows the fixed "Credential verification failed…" line. |
| `openid4vpWalletName`, `openid4vpWalletLogoUrl`, `openid4vpAppDownloadUri` | Wallet name, the logo drawn in the middle of the QR, and the "Download now" link. |

Strings live in the `wallet:` namespace of `esignet-service/data/i18n/*.yaml` (`wallet.*` keys for `t()`).

### BACK_BUTTON label parameters

`BackButtonRenderer` (type `BACK_BUTTON`) draws the page title with the back arrow. Two optional yaml fields extend it for the wallet steps:

| Field | Meaning |
|-------|---------|
| `align` | `center` centres the label in the row; the arrow stays at the start. |
| `labelParams` | Map of label parameter → `additionalData` key, either a plain key (`walletName: openid4vpWalletName`) or `{ source, default }`, where `default` is a template (`"{{t(wallet:default_name)}}"`) used until the executor has answered. The values replace `{{param(name)}}` / `{name}` in the resolved label. |

```yaml
- <<: *page_title
  label: "{{t(wallet:title)}}"        # "Login with {{param(walletName)}}"
  align: center
  labelParams:
    walletName:
      source: openid4vpWalletName
      default: "{{t(wallet:default_name)}}"
```

### `USER_CODE` — one-time code entry

`UserCodeRenderer` (registered for type `USER_CODE`) renders the eSignet UXD frames Desktop 13–18: the title and "Your phone is showing a 6-character code…" line, the segmented boxes with the divider, "Code expires in **mm:ss**" (an amber pill once under 30 s) with the "n attempts left" pill under it (`openid4vpUserCodeAttemptsLeft`, published from the first render on), the "Use letters and numbers only." / "Use numbers only." message when a disallowed character is typed or reaches the form (Desktop 15), the red "That code doesn't match…" error when the server reports a wrong code through `additionalData` (`openid4vpUserCodeError`; Desktop 17), and the "This code has expired" screen with its **Start again** button once the countdown runs out (Desktop 18; the step's "Verify" button is hidden, the "a code works for … only" line is worded from `openid4vpUserCodeValiditySecs`, and the button submits `restartAction`, `BACK_BUTTON` by default). It keeps the value in the SDK form under the component's `ref` (falling back to its `id`), so the step's normal `ACTION` submit button ("Verify") sends it. Options (flow yaml fields, all optional):

| Field | Default | Description |
|-------|---------|-------------|
| `length` | `6` | Number of boxes: `4`, `6` or `8`. |
| `showDivider` | `true` | Divider in the middle of the boxes. |
| `inputMode` | `alphanumeric` | `numeric` or `alphanumeric`; disallowed characters are dropped, letters are upper-cased. |
| `disabled` | `false` | Not editable; looks exactly like an editable field. |
| `value` | none | Prefilled value (pushed into the form on mount). |
| `showExpiry` | `true` | Show the countdown. |
| `expiresAtSource` / `expiresInSource` | `openid4vpUserCodeExpiresAt` / `openid4vpUserCodeExpiresIn` | `additionalData` keys the expiry is read from. |
| `validitySource` | `openid4vpUserCodeValiditySecs` | `additionalData` key with the code's full lifetime in seconds; words the expired screen ("one minute", "2 minutes", "90 seconds"; a generic line when absent). |
| `restartAction` | `BACK_BUTTON` | Flow action the expired screen's "Start again" submits. |

The underlying field, `UserCodeInput` (`src/components/UserCodeComponent/UserCodeInput.tsx`), has no SDK dependency and can be used anywhere: it takes the same options as props plus `value`/`defaultValue`, `onChange`, `onComplete`, `expiresAtMs`, `onExpire`, `error`, `hint` and the label strings. Typing fills a box and moves on, Backspace steps back, paste/autofill spreads the text over the boxes, arrow keys move the focus.

### Code Page (`/user-code`)

The phone side of the user-code step is a route outside the ThunderID flow: the wallet sends the phone to `<oidc-ui>/user-code#response_code=…` (a `?response_code=` query works too). `UserCodePage` exchanges the response code for the user code through `GET /openid4vp/user-code?response_code=…` (`src/services/user-code.service.ts`) and shows the "Your login code" card of the Figma file: "Use this code to finish logging in to <client>" (the relying party's name when the API returns `clientName`, a generic line otherwise), the code read-only in `UserCodeInput` without an expiry, a **Copy code** button that turns green "Copied" with a tick once pressed, and the "How to use it" steps with the "Never share this code with anyone." note. Invalid, expired or used links (4xx / 410) show the "link no longer valid" message, anything else a generic error. It renders without `ThunderIDProvider`, so its strings come from the `useAppTranslation` English fallbacks when no provider is present and from `code_page.*` otherwise, and its colours come from the fallbacks on `--primary-color` / `--secondary-color` in `public/theme/variables.css` (the provider is what normally sets `--thunderid-color-*` from the server theme).

### Flow wiring

`esignet-service/data/flows/flow-esignet.yaml` exposes the wallet option as the `acr_wallet` login button (ACR `mosip:idp:acr:linked-wallet`, label `button.login_wallet`) and chains:

```text
acr_wallet → prompt_wallet_qr (QR_CODE; creates the request on mount, then polls)
           ⇄ mock_wallet_verify (PENDING → STARTED → RECEIVED → VERIFIED)
           → prompt_user_code (USER_CODE + submit) ⇄ mock_wallet_user_code
           → basic_wallet_auth (CredentialsAuthExecutor) → authorization_check
```

The two `eSignetMockWallet*` executors are **local-testing stand-ins** for the OpenID4VP verifier (mosip/esignet#2798); they only run with `MOSIP_ESIGNET_AUTHN_PROVIDER=mock` and come with a mock wallet page the phone opens by scanning the QR code, plus a stand-in for `/openid4vp/user-code`. See `esignet-service/README.md` → "Mock wallet login" for the end-to-end recipe. When the real executors land, swap the names in the two `TASK_EXECUTION` nodes; the prompts and the components stay as they are.
