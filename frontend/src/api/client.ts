import axios from 'axios'
import { languageHeader } from './languageHeader'

const api = axios.create({
  baseURL: '/api',
  withCredentials: true,
})

api.interceptors.request.use((config) => {
  // An absolute URL ignores baseURL and may be another origin.
  if (!/^([a-z][a-z\d+.-]*:)?\/\//i.test(config.url ?? '')) config.headers.set(languageHeader())
  return config
})

api.interceptors.response.use(
  (response) => response,
  (error) => {
    // Let AuthContext / AppLayout handle redirects to avoid double redirects
    return Promise.reject(error)
  }
)

export default api
