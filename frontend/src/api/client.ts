import axios from 'axios'

const api = axios.create({
  baseURL: '/api',
  withCredentials: true,
})

api.interceptors.response.use(
  (response) => response,
  (error) => {
    // Let AuthContext / AppLayout handle redirects to avoid double redirects
    return Promise.reject(error)
  }
)

export default api
