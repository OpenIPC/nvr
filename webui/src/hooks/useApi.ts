import { useState, useEffect, useCallback } from 'react'
import { AxiosResponse } from 'axios'
import {
  getHostToken,
  isHostedInDesktop,
  notifyHostLogout,
  onHostToken,
} from '../host/hostBridge'

export function useAsync<T>(
  fn: () => Promise<AxiosResponse<T>>,
  deps: any[] = []
) {
  const [data, setData] = useState<T | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  /**
   * Перечитать данные.
   *
   * silent — не показывать индикатор загрузки. Нужен фоновому обновлению
   * (живой поток событий): подменять уже показанный список спиннером
   * нельзя, оператор как раз читает его.
   */
  const execute = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    setError(null)
    try {
      const res = await fn()
      setData(res.data)
    } catch (err: any) {
      setError(err.response?.data?.error || err.message)
    } finally {
      if (!silent) setLoading(false)
    }
  }, deps)

  useEffect(() => { execute() }, [execute])

  // Обёртки мемоизированы: на refetch завязаны useEffect'ы в страницах,
  // и новая функция на каждый рендер зацикливала бы их.
  const refetch = useCallback(() => execute(false), [execute])
  const refetchSilent = useCallback(() => execute(true), [execute])

  return { data, loading, error, refetch, refetchSilent }
}

export function useAuth() {
  // В настольном приложении токен приходит от оболочки и живёт только в
  // памяти: он уже хранится зашифрованным средствами Windows. В обычном
  // браузере — как раньше, в localStorage.
  const [token, setToken] = useState<string | null>(() =>
    isHostedInDesktop() ? getHostToken() : localStorage.getItem('token')
  )

  useEffect(() => {
    if (!isHostedInDesktop()) return
    // Оболочка может прислать токен чуть позже первого кадра.
    return onHostToken(setToken)
  }, [])

  const login = (t: string) => {
    if (!isHostedInDesktop()) {
      localStorage.setItem('token', t)
    }
    setToken(t)
  }

  const logout = () => {
    // Оболочку просим забыть токен: иначе она пришлёт его снова при
    // следующей загрузке страницы, и выход не состоится.
    if (isHostedInDesktop()) {
      notifyHostLogout()
    }
    localStorage.removeItem('token')
    // Токен продления — тоже: иначе после выхода следующий вход молча
    // подхватил бы старую сессию.
    localStorage.removeItem('refresh_token')
    setToken(null)
    window.location.href = '/login'
  }

  return { token, isAuthenticated: !!token, login, logout }
}