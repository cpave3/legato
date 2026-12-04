package dev.legato.mobile

import org.json.JSONObject
import java.net.URI

// What the app and the Legato web interface say to each other. The web side
// is web/src/lib/mobileShell.ts and web/src/hooks/useVoiceRecorder.ts; the
// page reaches the app through `window.ReactNativeWebView.postMessage`, the
// name the Expo app used, so servers built for it work unchanged.

// The name of the object the page posts to.
const val PAGE_BRIDGE ="ReactNativeWebView"

// bootstrapScript runs in the page before its own scripts. It signs the page
// in, and tells it what the app does for it (`window.legatoShell`: records,
// signs approvals, pairs its other servers as workers) with a key the page
// must send back: frames an agent's HTML runs in can post to the app too, and
// must not start the microphone. Only the top frame gets either.
fun bootstrapScript(baseUrl: String, token: String, shellKey: String): String {
    val value = JSONObject.quote(token)
    return pageScript(baseUrl,
        "localStorage.setItem(\"legato:token:local\",$value);" +
        "localStorage.setItem(${JSONObject.quote("legato:token:$baseUrl")},$value);" +
        "window.legatoShell={voice:1,voiceStream:1,approval:1,enroll:1,workers:1,theme:2,key:${JSONObject.quote(shellKey)}};"
        )
}

private fun pageScript(baseUrl: String, body: String): String =
    "if(window===window.top&&location.origin===${JSONObject.quote(requireNotNull(origin(baseUrl)))}){$body}"

fun themeScript(baseUrl: String, localId: String, effectiveId: String, followServer: Boolean): String =
    pageScript(baseUrl, themeStorage(localId, effectiveId, followServer) +
        "window.dispatchEvent(new Event('legato:theme-changed'));")

fun themeBootstrapScript(baseUrl: String, localId: String, effectiveId: String, followServer: Boolean): String =
    pageScript(baseUrl, themeStorage(localId, effectiveId, followServer))

private fun themeStorage(localId: String, effectiveId: String, followServer: Boolean): String {
    require(validThemeId(localId) && validThemeId(effectiveId)) { "Invalid theme ID" }
    return "localStorage.setItem('legato:app-theme',${JSONObject.quote(localId)});" +
        "localStorage.setItem('legato:theme-mode',${JSONObject.quote(if (followServer) "server" else "local")});" +
        "localStorage.setItem('legato:effective-app-theme',${JSONObject.quote(effectiveId)});"
}

fun themeResultScript(baseUrl: String, id: String, error: String?): String {
    val detail = JSONObject().put("id", id)
    error?.let { detail.put("error", it) }
    return pageScript(baseUrl, "window.dispatchEvent(new CustomEvent('legato:shell-theme',{detail:$detail}));")
}

// allowNavigation keeps the page on its own server; anything else is handed
// to the system.
fun allowNavigation(baseUrl: String, target: String): Boolean = origin(target)?.let { it == origin(baseUrl) } ?: false

private fun origin(url: String): String? = try {
    val uri = URI(url)
    val scheme = uri.scheme?.lowercase()
    val host = uri.host?.lowercase()
    if (scheme == null || host == null) null else {
        val port = uri.port
        val suffix = if (port == -1 || port == (if (scheme == "https") 443 else 80)) "" else ":$port"
        "$scheme://$host$suffix"
    }
// codeeval-ignore lost-errors/error-to-success: what is not an address has no origin, which null says
} catch (cause: Exception) {
    null
}

// Run in the page when the app returns to the foreground. Its value says
// whether the page still has something on screen (a loaded page whose root is
// empty has lost its interface), and the event tells the web app the person is
// back, so it can catch up on what it missed.
const val RETURN_SCRIPT =
    "(function(){var root=document.getElementById(\"root\");" +
        "var rendered=!root||root.childElementCount>0||document.readyState!==\"complete\";" +
        "try{window.dispatchEvent(new Event(\"legato:shell-return\"))}catch(e){}" +
        "return rendered})()"

// Run in the page when the app goes to the background, before the page is
// paused: the web app stops following what it streams (web/src/hooks/
// usePageInView.ts) and catches up on legato:shell-return.
const val LEAVE_SCRIPT =
    "(function(){try{window.dispatchEvent(new Event(\"legato:shell-leave\"))}catch(e){}})()"

// readPageAnswer reads the value RETURN_SCRIPT evaluated to. A page that
// cannot answer gives null.
fun readPageAnswer(result: String?): Boolean? = when (result) {
    "true" -> true
    "false" -> false
    else -> null
}

// voiceEventScript hands the page a `legato:shell-voice` event.
fun voiceEventScript(event: JSONObject): String =
    "(function(){try{window.dispatchEvent(new CustomEvent(\"legato:shell-voice\",{detail:$event}))}catch(e){}})()"

// What the page posts. Anything in the page can post, so nothing about a
// message is assumed.
sealed interface PageMessage {
    data class Theme(val key: String, val id: String) : PageMessage

    // Where the page wants to be brought back to if it has to be reopened.
    data class Restore(val url: String) : PageMessage

    // A request to start, stop or cancel a recording.
    data class Voice(val key: String, val action: String) : PageMessage

    // A request to start or stop streaming the microphone for a
    // conversation with the Reeve (ShellVoiceStream).
    data class VoiceStream(val key: String, val action: String) : PageMessage

    // A worker's page asks to open the main's page with the voice sheet open.
    data class OpenVoice(val key: String) : PageMessage

    // A request to open the approval sheet on one approval. Only the ID is
    // read: the app fetches the request itself.
    data class Approval(val key: String, val id: String) : PageMessage

    // A request to enroll this phone to sign approvals for the server.
    data class Enroll(val key: String) : PageMessage

    // A request for the app's other servers, which could become workers of
    // the page's server. id is the page's, a string or a number, sent back
    // as it came.
    data class WorkerCandidates(val key: String, val id: Any) : PageMessage

    // A request to open a main's pairing request on one of the app's servers
    // (server is its connection ID), after the person agrees in the app.
    // main is what the page calls its own server, for the confirm.
    data class OpenWorkerPairing(val key: String, val id: Any, val server: String, val main: String) : PageMessage

    data object Unknown : PageMessage

    companion object {
        fun parse(data: String): PageMessage {
            val message = try {
                JSONObject(data)
            } catch (cause: Exception) {
                return Unknown
            }
            // The worker messages are named `type` in the contract the
            // desktop app shares; the app's own messages name their kind
            // `legatoShell`. Either is read.
            return when (message.opt("legatoShell") ?: message.opt("type")) {
                "theme" -> {
                    val key = message.opt("key") as? String
                    val id = message.opt("id") as? String
                    if (key != null && id != null) Theme(key, id) else Unknown
                }
                "restore" -> (message.opt("url") as? String)?.let(::Restore) ?: Unknown
                "voice" -> {
                    val key = message.opt("key") as? String
                    val action = message.opt("action") as? String
                    if (key != null && action != null) Voice(key, action) else Unknown
                }
                "voice-stream" -> {
                    val key = message.opt("key") as? String
                    val action = message.opt("action") as? String
                    if (key != null && action != null) VoiceStream(key, action) else Unknown
                }
                "open-voice" -> (message.opt("key") as? String)?.let(::OpenVoice) ?: Unknown
                "approval" -> {
                    val key = message.opt("key") as? String
                    val id = message.opt("id") as? String
                    if (key != null && id != null && APPROVAL_ID.matches(id)) Approval(key, id) else Unknown
                }
                "enroll" -> (message.opt("key") as? String)?.let(::Enroll) ?: Unknown
                "workerCandidates" -> {
                    val key = message.opt("key") as? String
                    val id = requestId(message)
                    if (key != null && id != null) WorkerCandidates(key, id) else Unknown
                }
                "openWorkerPairing" -> {
                    val key = message.opt("key") as? String
                    val id = requestId(message)
                    val server = message.opt("server") as? String
                    if (key != null && id != null && server != null) OpenWorkerPairing(key, id, server, message.opt("main") as? String ?: "") else Unknown
                }
                else -> Unknown
            }
        }
    }
}

private val APPROVAL_ID = Regex("^ap-[0-9a-f]{8}$")

private fun requestId(message: JSONObject): Any? = when (val id = message.opt("id")) {
    is String, is Number -> id
    else -> null
}

// workerEventScript answers a worker request with a `legato:shell-worker`
// event; detail carries the request's id.
fun workerEventScript(detail: JSONObject): String =
    "(function(){try{window.dispatchEvent(new CustomEvent(\"legato:shell-worker\",{detail:$detail}))}catch(e){}})()"

// approvalEventScript tells the page how the approval sheet closed.
fun approvalEventScript(id: String, status: String, option: String?, error: String?): String {
    val detail = JSONObject().put("id", id).put("status", status)
    option?.let { detail.put("option", it) }
    error?.let { detail.put("error", it) }
    return "(function(){try{window.dispatchEvent(new CustomEvent(\"legato:shell-approval\",{detail:$detail}))}catch(e){}})()"
}

// enrollEventScript tells the page how enrolling this phone went.
fun enrollEventScript(status: String, error: String?): String {
    val detail = JSONObject().put("status", status)
    error?.let { detail.put("error", it) }
    return "(function(){try{window.dispatchEvent(new CustomEvent(\"legato:shell-enroll\",{detail:$detail}))}catch(e){}})()"
}
