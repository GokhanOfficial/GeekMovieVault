import axios from 'axios'
import { languageHeader } from './languageHeader'
import { reportApiFailure, reportApiSuccess } from '../auth/sessionNotice'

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
