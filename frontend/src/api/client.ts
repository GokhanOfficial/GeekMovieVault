import axios, { type AxiosRequestConfig } from 'axios'
import { languageHeader } from './languageHeader'
import { reportApiFailure, reportApiSuccess } from '../auth/sessionNotice'
import { pauseUnfinishedImages } from '../lib/cancelImage'

declare module 'axios' {
  export interface AxiosRequestConfig {
    /** Opt out of pausing in-flight artwork (for quiet background requests). */
    skipArtworkPause?: boolean
  }
}

const api = axios.create({
  baseURL: '/api',
  withCredentials: true,
})

function withArtworkPriority<T>(config: AxiosRequestConfig | undefined, run: () => Promise<T>): Promise<T> {
  if (config?.skipArtworkPause) return run()
  const release = pauseUnfinishedImages()
  const signal = config?.signal instanceof AbortSignal ? config.signal : undefined
  const done = () => {
    signal?.removeEventListener('abort', done)
    release()
  }
  if (signal?.aborted) {
    done()
  } else {
    signal?.addEventListener('abort', done, { once: true })
  }
  try {
    return run().finally(done)
  } catch (err) {
    done()
    throw err
  }
}

// Wrap every instance dispatch method directly so even synchronous or non-Axios
// failures (such as URIError before an adapter runs) always release the artwork hold.
const rawRequest = api.request.bind(api)
const rawGet = api.get.bind(api)
const rawDelete = api.delete.bind(api)
const rawHead = api.head.bind(api)
const rawOptions = api.options.bind(api)
const rawPost = api.post.bind(api)
const rawPut = api.put.bind(api)
const rawPatch = api.patch.bind(api)

api.request = ((config) => withArtworkPriority(config, () => rawRequest(config))) as typeof api.request
api.get = ((url, config) => withArtworkPriority(config, () => rawGet(url, config))) as typeof api.get
api.delete = ((url, config) => withArtworkPriority(config, () => rawDelete(url, config))) as typeof api.delete
api.head = ((url, config) => withArtworkPriority(config, () => rawHead(url, config))) as typeof api.head
api.options = ((url, config) => withArtworkPriority(config, () => rawOptions(url, config))) as typeof api.options
api.post = ((url, data, config) => withArtworkPriority(config, () => rawPost(url, data, config))) as typeof api.post
api.put = ((url, data, config) => withArtworkPriority(config, () => rawPut(url, data, config))) as typeof api.put
api.patch = ((url, data, config) => withArtworkPriority(config, () => rawPatch(url, data, config))) as typeof api.patch

api.interceptors.request.use((config) => {
  // An absolute URL ignores baseURL and may be another origin.
  if (!/^([a-z][a-z\d+.-]*:)?\/\//i.test(config.url ?? '')) config.headers.set(languageHeader())
  return config
})

api.interceptors.response.use(
  (response) => {
    reportApiSuccess()
    return response
  },
  (error) => {
    // Only a notice: a failed request never moves the viewer off the page.
    reportApiFailure(error)
    return Promise.reject(error)
  }
)

export default api
