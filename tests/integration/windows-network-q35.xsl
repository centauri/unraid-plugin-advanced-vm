<?xml version="1.0"?>
<!-- SPDX-License-Identifier: GPL-2.0-only -->
<!-- Test fixture only: transform the isolated, stopped recovery copy to Q35.
     Disk, firmware, NVRAM, guest identity and agent channel remain private.
     Root ports 6-8 are intentionally empty when Windows starts. -->
<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:output method="xml" indent="yes"/>
  <xsl:template match="@*|node()">
    <xsl:copy><xsl:apply-templates select="@*|node()"/></xsl:copy>
  </xsl:template>
  <xsl:template match="/domain/os/type/@machine">
    <xsl:attribute name="machine">pc-q35-9.2</xsl:attribute>
  </xsl:template>
  <xsl:template match="/domain/devices/controller[@type='pci' or @type='usb']"/>
  <xsl:template match="/domain/devices">
    <xsl:copy>
      <xsl:apply-templates select="@*|node()"/>
      <controller type="pci" index="0" model="pcie-root"/>
      <xsl:call-template name="ports"><xsl:with-param name="index" select="1"/></xsl:call-template>
      <controller type="usb" index="0" model="qemu-xhci" ports="15">
        <address type="pci" domain="0" bus="5" slot="0" function="0"/>
      </controller>
    </xsl:copy>
  </xsl:template>
  <xsl:template name="ports">
    <xsl:param name="index"/>
    <controller type="pci" index="{$index}" model="pcie-root-port">
      <model name="pcie-root-port"/>
      <target chassis="{$index}" port="{$index + 16}" hotplug="on"/>
      <address type="pci" domain="0" bus="0" slot="{$index + 1}" function="0"/>
    </controller>
    <xsl:if test="$index &lt; 8"><xsl:call-template name="ports"><xsl:with-param name="index" select="$index + 1"/></xsl:call-template></xsl:if>
  </xsl:template>
  <xsl:template match="/domain/devices/disk/address[@type='pci']">
    <address type="pci" domain="0" bus="1" slot="0" function="0"/>
  </xsl:template>
  <xsl:template match="/domain/devices/controller[@type='virtio-serial']/address">
    <address type="pci" domain="0" bus="2" slot="0" function="0"/>
  </xsl:template>
  <xsl:template match="/domain/devices/interface/address">
    <address type="pci" domain="0" bus="3" slot="0" function="0"/>
  </xsl:template>
  <xsl:template match="/domain/devices/memballoon/address">
    <address type="pci" domain="0" bus="4" slot="0" function="0"/>
  </xsl:template>
  <xsl:template match="/domain/devices/video/address">
    <address type="pci" domain="0" bus="0" slot="1" function="0"/>
  </xsl:template>
</xsl:stylesheet>
