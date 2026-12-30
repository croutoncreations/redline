package com.croutoncreations.redline

/** [QueueSource] backed by the gomobile-bound Go core. */
class CoreQueueSource(private val client: CoreClientHolder) : QueueSource {

    override fun fetchQueueJson(providerAccountId: String): String =
        client.client().fetchQueue(providerAccountId)

    override fun controlProvider(providerAccountId: String, control: String) {
        client.client().controlProvider(providerAccountId, control)
    }

    override fun isUnauthorized(error: Throwable): Boolean = client.isUnauthorized(error)

    override fun isEntitlementRefused(error: Throwable): Boolean =
        client.isEntitlementRefused(error)

    override fun isHostOffline(error: Throwable): Boolean = client.isHostOffline(error)

    override fun isTooManyPhones(error: Throwable): Boolean = client.isTooManyPhones(error)
}
