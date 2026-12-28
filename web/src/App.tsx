import { useState } from 'react'

import Account from './Account'
import { useMe } from './auth'
import CompleteSignIn from './CompleteSignIn'
import HealthStatus from './HealthStatus'
import SignInForm from './SignInForm'

function App() {
  // There are only two pages so far, so the path is checked directly. A
  // router can come when the club pages arrive.
  const [path, setPath] = useState(window.location.pathname)

  function leaveSignInPage() {
    // Replacing the history entry also removes the token from the address bar.
    window.history.replaceState(null, '', '/')
    setPath('/')
  }

  return (
    <main>
      <h1>Corkboard</h1>
      {path === '/sign-in' ? <CompleteSignIn onDone={leaveSignInPage} /> : <Home />}
      <HealthStatus />
    </main>
  )
}

function Home() {
  const me = useMe()

  if (me.isPending) {
    return <p role="status">Loading…</p>
  }
  if (me.isError) {
    return <p role="alert">{me.error.message}</p>
  }
  return me.data ? <Account me={me.data} /> : <SignInForm />
}

export default App
