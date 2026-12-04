package dev.legato.mobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PageContractTest {
    @Test
    fun `theme bootstrap delivery and acknowledgement run only on the server top frame without echo`() {
        // codeeval-ignore lost-errors/error-to-success: no node to run is a skipped test, not a failed one
        org.junit.Assume.assumeTrue(runCatching { ProcessBuilder("node", "--version").start().waitFor() == 0 }.getOrDefault(false))
        for (id in listOf("legato", "dracula", "ocular-light", "ocular-dark", "ocular-light-vivid", "ocular-dark-vivid"))
        for (follow in listOf(false, true))
        for (top in listOf(true, false)) for (origin in listOf("https://mac.example", "https://other.example")) {
            val scripts = listOf(
                bootstrapScript("https://mac.example:443", "token", "secret") + themeBootstrapScript("https://mac.example", id, "ocular-dark", follow),
                themeScript("https://mac.example", id, "ocular-dark", follow) + themeResultScript("https://mac.example", id, null),
                themeResultScript("https://mac.example", id, "Disk \"full\" </script>"),
            )
            for ((index, script) in scripts.withIndex()) {
                val program = """
                    const calls = [];
                    const location = {origin: '$origin'};
                    const window = {dispatchEvent(e) { calls.push([e.type, e.detail]); },
                        addEventListener() { throw Error('must not install an echo listener'); }};
                    window.top = ${if (top) "window" else "{}"};
                    const stored = {'legato:terminal-theme': 'classic'};
                    const localStorage = {setItem(k,v) {calls.push([k,v]); stored[k]=v;}};
                    class CustomEvent {constructor(type, options) {this.type=type; this.detail=options.detail;}}
                    $script
                    console.log(JSON.stringify({calls, stored, theme: window.legatoShell?.theme ?? null}));
                """.trimIndent()
                val process = ProcessBuilder("node", "-e", program).redirectErrorStream(true).start()
                val output = process.inputStream.bufferedReader().readText()
                assertEquals(output, 0, process.waitFor())
                val result = org.json.JSONObject(output)
                assertEquals("classic", result.getJSONObject("stored").getString("legato:terminal-theme"))
                val calls = result.getJSONArray("calls")
                if (!top || origin != "https://mac.example") {
                    assertEquals(0, calls.length())
                    assertTrue(result.isNull("theme"))
                } else when (index) {
                    0 -> {
                        assertEquals(2, result.getInt("theme"))
                        assertEquals("legato:app-theme", calls.getJSONArray(2).getString(0))
                        assertEquals(id, calls.getJSONArray(2).getString(1))
                        assertEquals("legato:theme-mode", calls.getJSONArray(3).getString(0))
                        assertEquals(if (follow) "server" else "local", calls.getJSONArray(3).getString(1))
                        assertEquals("legato:effective-app-theme", calls.getJSONArray(4).getString(0))
                        assertEquals("ocular-dark", calls.getJSONArray(4).getString(1))
                        assertEquals(5, calls.length())
                    }
                    1 -> {
                        assertEquals("legato:app-theme", calls.getJSONArray(0).getString(0))
                        assertEquals(id, calls.getJSONArray(0).getString(1))
                        assertEquals("legato:theme-changed", calls.getJSONArray(3).getString(0))
                        assertEquals("legato:shell-theme", calls.getJSONArray(4).getString(0))
                        assertEquals("legato:theme-mode", calls.getJSONArray(1).getString(0))
                        assertEquals(if (follow) "server" else "local", calls.getJSONArray(1).getString(1))
                        assertEquals("legato:effective-app-theme", calls.getJSONArray(2).getString(0))
                        assertEquals("ocular-dark", calls.getJSONArray(2).getString(1))
                        val detail = calls.getJSONArray(4).getJSONObject(1)
                        assertEquals(id, detail.getString("id"))
                        assertFalse(detail.has("error"))
                        assertEquals(5, calls.length())
                    }
                    2 -> {
                        assertEquals(1, calls.length())
                        assertEquals("legato:shell-theme", calls.getJSONArray(0).getString(0))
                        val detail = calls.getJSONArray(0).getJSONObject(1)
                        assertEquals(id, detail.getString("id"))
                        assertEquals("Disk \"full\" </script>", detail.getString("error"))
                    }
                }
            }
        }
    }

    @Test
    fun `signs the page in with the token, escaped`() {
        val script = bootstrapScript("https://mac.example", "a\"b", shellKey = "k1")
        assertTrue(script.contains("legato:token:local"))
        assertTrue(script.contains("legato:token:https://mac.example"))
        assertTrue(script.contains("\"a\\\"b\""))
    }

    @Test
    fun `tells only the top frame it can record, with the page's key`() {
        val script = bootstrapScript("https://mac.example", "t", shellKey = "k1")
        assertTrue(script.contains("window.legatoShell={voice:1,voiceStream:1,approval:1,enroll:1,workers:1,theme:2,key:\"k1\"}"))
        assertTrue(script.startsWith("if(window===window.top&&location.origin===" ))
    }

    @Test
    fun `keeps the page on its own server`() {
        assertTrue(allowNavigation("https://mac.example", "https://mac.example/board"))
        assertFalse(allowNavigation("https://mac.example", "https://evil.example"))
        assertFalse(allowNavigation("https://mac.example", "http://mac.example/board"))
        assertFalse(allowNavigation("https://mac.example", "not a url"))
    }

    @Test
    fun `reads what the page posts, and nothing it does not understand`() {
        assertEquals(PageMessage.Restore("http://d:3080/agents?task=a"), PageMessage.parse("""{"legatoShell":"restore","url":"http://d:3080/agents?task=a"}"""))
        assertEquals(PageMessage.Voice(key = "k", action = "start"), PageMessage.parse("""{"legatoShell":"voice","key":"k","action":"start"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"restore","url":5}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("[1,2]"))
        assertEquals(PageMessage.Unknown, PageMessage.parse("not json"))
    }

    @Test
    fun `reads whether the page still has something on screen`() {
        assertEquals(true, readPageAnswer("true"))
        assertEquals(false, readPageAnswer("false"))
        // A renderer that is gone answers nothing, or null.
        assertEquals(null, readPageAnswer("null"))
        assertEquals(null, readPageAnswer(null))
    }

    @Test
    fun `reads an approval request, and only its ID`() {
        assertEquals(PageMessage.Approval("k1", "ap-12345678"), PageMessage.parse("""{"legatoShell":"approval","key":"k1","id":"ap-12345678","title":"forged","canonical":"x"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"approval","key":"k1"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"approval","key":"k1","id":"../../api/x"}"""))
        assertEquals(PageMessage.Enroll("k1"), PageMessage.parse("""{"legatoShell":"enroll","key":"k1"}"""))
    }

    @Test
    fun `tells the page how an approval and an enrollment went`() {
        val approval = approvalEventScript("ap-1", "decided", "once", null)
        assertTrue(approval.contains("legato:shell-approval"))
        assertTrue(approval.contains("\"option\":\"once\""))
        val enroll = enrollEventScript("error", "it's \"broken\"")
        assertTrue(enroll.contains("legato:shell-enroll"))
        assertTrue(enroll.contains("it's \\\"broken\\\""))
    }

    @Test
    fun `reads a request for the servers the app could add as workers`() {
        assertEquals(PageMessage.WorkerCandidates("k1", "r1"), PageMessage.parse("""{"legatoShell":"workerCandidates","key":"k1","id":"r1"}"""))
        // The contract names the kind `type`; either is read.
        assertEquals(PageMessage.WorkerCandidates("k1", 7), PageMessage.parse("""{"type":"workerCandidates","key":"k1","id":7}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"workerCandidates","key":"k1"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"workerCandidates","id":"r1"}"""))
    }

    @Test
    fun `reads a request to pair a server as a worker`() {
        assertEquals(
            PageMessage.OpenWorkerPairing("k1", "r2", server = "c-2", main = "studio"),
            PageMessage.parse("""{"legatoShell":"openWorkerPairing","key":"k1","id":"r2","server":"c-2","main":"studio"}"""),
        )
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"openWorkerPairing","key":"k1","id":"r2","main":"studio"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"openWorkerPairing","key":"k1","id":{},"server":"c-2","main":"studio"}"""))
        // A page that names no main still gets a confirm, which names the page's server.
        assertEquals(PageMessage.OpenWorkerPairing("k1", "r2", server = "c-2", main = ""), PageMessage.parse("""{"legatoShell":"openWorkerPairing","key":"k1","id":"r2","server":"c-2"}"""))
    }

    @Test
    fun `answers the page with a worker event`() {
        val script = workerEventScript(org.json.JSONObject().put("id", "r1").put("cancelled", true))
        assertTrue(script.contains("legato:shell-worker"))
        assertTrue(script.contains("\"id\":\"r1\""))
        assertTrue(script.contains("\"cancelled\":true"))
    }

    @Test
    fun `reads a request to stream the microphone, and to open the main's voice`() {
        assertEquals(PageMessage.VoiceStream(key = "k", action = "start"), PageMessage.parse("""{"legatoShell":"voice-stream","key":"k","action":"start"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"voice-stream","key":"k"}"""))
        assertEquals(PageMessage.OpenVoice(key = "k"), PageMessage.parse("""{"legatoShell":"open-voice","key":"k"}"""))
        assertEquals(PageMessage.Unknown, PageMessage.parse("""{"legatoShell":"open-voice"}"""))
    }
}
