/* SPDX-License-Identifier: BSD-3-Clause */

#include <errno.h>
#include <ifaddrs.h>
#include <string.h>
#include <unistd.h>
#include <linux/rtnetlink.h>

#include "reachd.h"

struct lookup {
	int          family;
	int          ifindex;	/* 0 for any interface */

	int          found;
	unsigned int metric;
	int          oif;
	int          has_gw;
	union addr   gw;
};

static int is_same(const struct sockaddr *a, const struct sockaddr *b)
{
	if (a->sa_family == AF_INET)
		return ((struct sockaddr_in *)a)->sin_addr.s_addr ==
			((struct sockaddr_in *)b)->sin_addr.s_addr;

	return IN6_ARE_ADDR_EQUAL(&((struct sockaddr_in6 *)a)->sin6_addr,
				  &((struct sockaddr_in6 *)b)->sin6_addr);
}

/* The other end of a point-to-point link, when its address is known */
static int peer(int ifindex, int family, union addr *gw)
{
	struct ifaddrs *ifas, *ifa;
	char ifname[IFNAMSIZ];
	int rc = -1;

	if (!if_indextoname(ifindex, ifname) || getifaddrs(&ifas))
		return -1;

	for (ifa = ifas; ifa; ifa = ifa->ifa_next) {
		if (strcmp(ifa->ifa_name, ifname) || !(ifa->ifa_flags & IFF_POINTOPOINT))
			continue;
		if (!ifa->ifa_addr || ifa->ifa_addr->sa_family != family || !ifa->ifa_dstaddr)
			continue;
		/* Without a peer the kernel reports our own address */
		if (is_same(ifa->ifa_addr, ifa->ifa_dstaddr))
			continue;

		memcpy(gw, ifa->ifa_dstaddr, family == AF_INET ? sizeof(gw->sin) : sizeof(gw->sin6));
		rc = 0;
		break;
	}
	freeifaddrs(ifas);

	return rc;
}

static void nexthop(struct lookup *lu, unsigned int metric, int oif, unsigned int flags,
		    const struct rtattr *gw)
{
	if (flags & (RTNH_F_DEAD | RTNH_F_LINKDOWN))
		return;
	if (lu->ifindex && lu->ifindex != oif)
		return;
	if (lu->found && metric >= lu->metric)
		return;

	lu->found = 1;
	lu->metric = metric;
	lu->oif = oif;
	lu->has_gw = !!gw;
	memset(&lu->gw, 0, sizeof(lu->gw));
	lu->gw.sa.sa_family = lu->family;
	if (!gw)
		return;

	if (lu->family == AF_INET) {
		memcpy(&lu->gw.sin.sin_addr, RTA_DATA(gw), sizeof(lu->gw.sin.sin_addr));
	} else {
		memcpy(&lu->gw.sin6.sin6_addr, RTA_DATA(gw), sizeof(lu->gw.sin6.sin6_addr));
		if (IN6_IS_ADDR_LINKLOCAL(&lu->gw.sin6.sin6_addr))
			lu->gw.sin6.sin6_scope_id = oif;
	}
}

static void parse(struct rtattr **tb, struct rtattr *rta, int len)
{
	memset(tb, 0, (RTA_MAX + 1) * sizeof(*tb));
	for (; RTA_OK(rta, len); rta = RTA_NEXT(rta, len)) {
		if (rta->rta_type <= RTA_MAX)
			tb[rta->rta_type] = rta;
	}
}

static void route(struct lookup *lu, struct nlmsghdr *nlh)
{
	struct rtattr *tb[RTA_MAX + 1], *nhtb[RTA_MAX + 1];
	struct rtmsg *rtm = NLMSG_DATA(nlh);
	unsigned int metric = 0;
	struct rtnexthop *nh;
	int len;

	if (nlh->nlmsg_type != RTM_NEWROUTE || rtm->rtm_family != lu->family)
		return;
	if (rtm->rtm_dst_len || rtm->rtm_table != RT_TABLE_MAIN || rtm->rtm_type != RTN_UNICAST)
		return;

	parse(tb, RTM_RTA(rtm), RTM_PAYLOAD(nlh));
	if (tb[RTA_PRIORITY])
		metric = *(unsigned int *)RTA_DATA(tb[RTA_PRIORITY]);

	if (!tb[RTA_MULTIPATH]) {
		if (tb[RTA_OIF])
			nexthop(lu, metric, *(int *)RTA_DATA(tb[RTA_OIF]), rtm->rtm_flags, tb[RTA_GATEWAY]);
		return;
	}

	nh = RTA_DATA(tb[RTA_MULTIPATH]);
	len = RTA_PAYLOAD(tb[RTA_MULTIPATH]);
	while (len >= (int)sizeof(*nh) && RTNH_OK(nh, len)) {
		parse(nhtb, RTNH_DATA(nh), nh->rtnh_len - RTNH_LENGTH(0));
		nexthop(lu, metric, nh->rtnh_ifindex, nh->rtnh_flags, nhtb[RTA_GATEWAY]);
		len -= RTNH_ALIGN(nh->rtnh_len);
		nh = RTNH_NEXT(nh);
	}
}

/* Find the default route with the lowest metric in the kernel */
static int dump(struct lookup *lu)
{
	struct {
		struct nlmsghdr nlh;
		struct rtmsg    rtm;
	} req = {
		.nlh.nlmsg_len   = sizeof(req),
		.nlh.nlmsg_type  = RTM_GETROUTE,
		.nlh.nlmsg_flags = NLM_F_REQUEST | NLM_F_DUMP,
		.rtm.rtm_family  = lu->family,
	};
	char buf[32768] __attribute__((aligned(NLMSG_ALIGNTO)));
	struct nlmsghdr *nlh;
	int sd, rc = -1;
	ssize_t len;

	sd = socket(AF_NETLINK, SOCK_RAW | SOCK_CLOEXEC, NETLINK_ROUTE);
	if (sd < 0)
		return -1;
	if (send(sd, &req, sizeof(req), 0) < 0)
		goto done;

	while ((len = recv(sd, buf, sizeof(buf), 0)) > 0) {
		for (nlh = (struct nlmsghdr *)buf; NLMSG_OK(nlh, len); nlh = NLMSG_NEXT(nlh, len)) {
			if (nlh->nlmsg_type == NLMSG_DONE) {
				rc = 0;
				goto done;
			}
			if (nlh->nlmsg_type == NLMSG_ERROR)
				goto done;
			route(lu, nlh);
		}
	}
done:
	close(sd);
	return rc;
}

int gateway_lookup(const char *ifname, union addr *gw)
{
	const int families[] = { AF_INET, AF_INET6 };
	int ifindex = 0;

	if (ifname[0]) {
		ifindex = if_nametoindex(ifname);
		if (!ifindex)
			return -1;
	}

	for (size_t i = 0; i < sizeof(families) / sizeof(families[0]); i++) {
		struct lookup lu = { .family = families[i], .ifindex = ifindex };

		if (dump(&lu) || !lu.found)
			continue;
		if (lu.has_gw) {
			*gw = lu.gw;
			return 0;
		}
		if (!peer(lu.oif, lu.family, gw))
			return 0;
	}

	return -1;
}
